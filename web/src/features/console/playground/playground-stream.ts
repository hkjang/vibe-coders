import { apiClient } from "@/shared/api/client";
import { playgroundStreamPath, type PlaygroundStreamRequest } from "@/shared/api/domains/console-playground";
import { endpoints } from "@/shared/api/endpoints";
import { AppError, isAppError } from "@/shared/api/error";
import { tokenStore } from "@/shared/auth/token-store";

// Transport of `POST /me/playground/stream`. The answer is read with `fetch` and a
// `ReadableStream` (the JSON client cannot hand out tokens as they arrive), and it
// carries the same session headers the JSON client sends. Messages thrown from here
// are never shown as they are, except `serverMessage` of a policy block.

export const playgroundRouteId = "my.playground";

export interface PlaygroundStreamUsage {
  promptTokens?: number;
  completionTokens?: number;
  totalTokens?: number;
}

export interface PlaygroundStreamHandlers {
  onContent?: (delta: string) => void;
  onUsage?: (usage: PlaygroundStreamUsage) => void;
  /** Called once, when the response headers of the stream arrive. */
  onOpen?: (meta: { requestId?: string }) => void;
}

export interface PlaygroundStreamOutcome {
  content: string;
  finishReason: string;
  usage: PlaygroundStreamUsage;
  requestId?: string;
}

/** What went wrong, in the terms the screen explains it by. */
export type PlaygroundFailureKind =
  | "aborted"
  | "no_key"
  | "scope"
  /** 403 `playground_session_required`: the caller used an API key, not a signed-in session. */
  | "session_required"
  | "key_not_found"
  | "rate_limited"
  | "blocked"
  | "auth"
  | "network"
  | "interrupted"
  | "server"
  | "invalid";

export interface PlaygroundFailure {
  kind: PlaygroundFailureKind;
  /** The server's own explanation; shown for policy and validation refusals. */
  serverMessage?: string;
  code?: string;
  status?: number;
  requestId?: string;
  /** Seconds from `Retry-After`, when the server sent one. */
  retryAfterSeconds?: number;
}

interface FailureDetails {
  playground: PlaygroundFailure;
}

function failure(message: string, value: PlaygroundFailure, cause?: unknown): AppError {
  const kind =
    value.kind === "aborted"
      ? "aborted"
      : value.kind === "auth"
        ? "auth"
        : value.kind === "scope" || value.kind === "session_required"
          ? "permission"
          : value.kind === "network" || value.kind === "interrupted"
            ? "network"
            : "http";
  const details: FailureDetails = { playground: value };
  return new AppError(message, {
    kind,
    status: value.status,
    code: value.code,
    requestId: value.requestId,
    retryable: value.kind === "network" || value.kind === "interrupted" || value.kind === "server",
    details,
    cause,
  });
}

/** Reads back what `streamPlayground` threw. Unknown errors count as a server failure. */
export function playgroundFailureOf(error: unknown): PlaygroundFailure {
  if (isAppError(error)) {
    const details = error.details;
    if (typeof details === "object" && details !== null && "playground" in details) {
      return (details as FailureDetails).playground;
    }
    if (error.kind === "aborted") return { kind: "aborted" };
    if (error.kind === "auth") return { kind: "auth", status: error.status, requestId: error.requestId };
    if (error.kind === "network" || error.kind === "timeout") return { kind: "network" };
  }
  return { kind: "server" };
}

function textOf(value: unknown): string {
  return typeof value === "string" ? value : "";
}

function countOf(value: unknown): number | undefined {
  return typeof value === "number" && Number.isFinite(value) && value >= 0 ? value : undefined;
}

/** `Retry-After` is either a number of seconds or an HTTP date. */
export function retryAfterSeconds(header: string | null, now = Date.now()): number | undefined {
  if (!header) return undefined;
  const trimmed = header.trim();
  if (/^\d+(\.\d+)?$/u.test(trimmed)) return Math.min(Math.ceil(Number(trimmed)), 86_400);
  const at = Date.parse(trimmed);
  if (Number.isNaN(at)) return undefined;
  return Math.min(Math.max(Math.ceil((at - now) / 1000), 0), 86_400);
}

interface ErrorBody {
  message: string;
  code: string;
  /** OpenAI style error family, e.g. `quota_error`. */
  type: string;
}

function errorBodyOf(parsed: unknown): ErrorBody | undefined {
  if (typeof parsed !== "object" || parsed === null || !("error" in parsed)) return undefined;
  const error = (parsed as { error: unknown }).error;
  if (typeof error === "string") return { message: error, code: "", type: "" };
  if (typeof error !== "object" || error === null) return undefined;
  const fields = error as { message?: unknown; code?: unknown; type?: unknown };
  return { message: textOf(fields.message), code: textOf(fields.code), type: textOf(fields.type) };
}

// Refusals the gateway explains itself: DLP (`dlp_request_blocked`), model policy
// (`model_denied`), quota (`quota_error`) and budget (`budget_denied`).
const blockCodes = /dlp|policy|guard|blocked|content_filter|quota|budget|model_denied|provider_denied/iu;
const scopeCodes = new Set(["", "scope_missing", "scope_denied", "forbidden", "permission_denied"]);

/** Maps an HTTP refusal (or an error event inside the stream) to a failure. */
export function classifyPlaygroundRefusal(
  status: number,
  body: ErrorBody | undefined,
  meta: { requestId?: string; retryAfter?: number } = {},
): PlaygroundFailure {
  const code = body?.code ?? "";
  const family = `${code} ${body?.type ?? ""}`;
  const base = {
    status,
    code: code || body?.type || undefined,
    requestId: meta.requestId,
    serverMessage: body?.message || undefined,
  };
  if (status === 409 && code === "playground_no_key") return { ...base, kind: "no_key" };
  if (status === 401) return { ...base, kind: "auth" };
  if (status === 404) return { ...base, kind: "key_not_found" };
  if (status === 429) {
    // A spent quota answers 429 too; it is a limit to raise, not a pause to wait out.
    if (code !== "rate_limit_exceeded" && blockCodes.test(family)) return { ...base, kind: "blocked" };
    return { ...base, kind: "rate_limited", retryAfterSeconds: meta.retryAfter };
  }
  if (status === 403 && code === "playground_session_required") return { ...base, kind: "session_required" };
  // Other refusals (`ip_denied`, policy) are explained by the server's own message.
  if (status === 403) return { ...base, kind: scopeCodes.has(code) ? "scope" : "blocked" };
  if (status >= 500) return { ...base, kind: "server", serverMessage: undefined };
  if (blockCodes.test(family)) return { ...base, kind: "blocked" };
  return { ...base, kind: "invalid" };
}

function streamHeaders(): Headers {
  // The same headers `ApiClient.headers` sets; the gateway has no CSRF token because
  // the session travels in `Authorization`, not in a cookie.
  const headers = new Headers({
    Accept: "text/event-stream",
    "Content-Type": "application/json",
    "X-Vibe-UI": "app",
    "X-Vibe-UI-Version": __UI_VERSION__,
    "X-Vibe-Route": playgroundRouteId,
  });
  const token = tokenStore.getAccessToken() || tokenStore.getLegacyToken();
  if (token) headers.set("Authorization", `Bearer ${token}`);
  return headers;
}

function discard(response: Response): void {
  void response.body?.cancel().catch(() => undefined);
}

/**
 * One event block of the stream. Returns `true` on `[DONE]`. Split out so the
 * parsing can be tested without a network.
 */
export function consumePlaygroundEvent(
  block: string,
  outcome: PlaygroundStreamOutcome,
  handlers: PlaygroundStreamHandlers,
): boolean {
  let done = false;
  let eventName = "";
  for (const rawLine of block.split("\n")) {
    const line = rawLine.endsWith("\r") ? rawLine.slice(0, -1) : rawLine;
    if (line.startsWith("event:")) {
      eventName = line.slice(6).trim();
      continue;
    }
    if (!line.startsWith("data:")) continue;
    const payload = line.slice(5).trim();
    if (payload === "") continue;
    if (payload === "[DONE]") {
      done = true;
      continue;
    }
    let chunk: unknown;
    try {
      chunk = JSON.parse(payload);
    } catch {
      continue;
    }
    if (typeof chunk !== "object" || chunk === null) continue;
    const errorBody = errorBodyOf(chunk);
    if (errorBody || eventName === "error") {
      const refusal = classifyPlaygroundRefusal(0, errorBody, { requestId: outcome.requestId });
      throw failure("stream error event", {
        ...refusal,
        status: undefined,
        kind: refusal.kind === "blocked" ? "blocked" : "interrupted",
      });
    }
    const fields = chunk as {
      choices?: ReadonlyArray<{ delta?: { content?: unknown }; finish_reason?: unknown }>;
      usage?: { prompt_tokens?: unknown; completion_tokens?: unknown; total_tokens?: unknown } | null;
    };
    const choice = fields.choices?.[0];
    const content = textOf(choice?.delta?.content);
    if (content) {
      outcome.content += content;
      handlers.onContent?.(content);
    }
    if (typeof choice?.finish_reason === "string" && choice.finish_reason) {
      outcome.finishReason = choice.finish_reason;
    }
    if (fields.usage) {
      outcome.usage = {
        promptTokens: countOf(fields.usage.prompt_tokens),
        completionTokens: countOf(fields.usage.completion_tokens),
        totalTokens: countOf(fields.usage.total_tokens),
      };
      handlers.onUsage?.(outcome.usage);
    }
  }
  return done;
}

/**
 * Sends the conversation and reads the answer as server-sent events. Rejects with an
 * `AppError` whose failure is read by `playgroundFailureOf`; text that already
 * arrived has been delivered through `onContent` and stays with the caller.
 */
export async function streamPlayground(
  body: PlaygroundStreamRequest,
  handlers: PlaygroundStreamHandlers = {},
  signal?: AbortSignal,
): Promise<PlaygroundStreamOutcome> {
  const assertReceiving = (received?: Response): void => {
    if (signal?.aborted) {
      if (received) discard(received);
      throw failure("aborted", { kind: "aborted" });
    }
  };
  const send = async (): Promise<Response> => {
    try {
      return await fetch(playgroundStreamPath, {
        method: "POST",
        headers: streamHeaders(),
        body: JSON.stringify(body),
        credentials: "same-origin",
        cache: "no-store",
        signal,
      });
    } catch (cause) {
      if (signal?.aborted) throw failure("aborted", { kind: "aborted" }, cause);
      throw failure("network", { kind: "network" }, cause);
    }
  };

  assertReceiving();
  const tokenAtStart = tokenStore.getAccessToken();
  let response = await send();
  assertReceiving(response);

  // An expired access token: renew the session the way the JSON client does (one
  // shared refresh for every caller), then send the conversation once more.
  if (response.status === 401 && tokenStore.getRefreshToken()) {
    discard(response);
    if (tokenStore.getAccessToken() === tokenAtStart) {
      try {
        await apiClient.request(endpoints.domains.consolePlayground.models, {
          signal,
          routeId: playgroundRouteId,
        });
      } catch (cause) {
        if (signal?.aborted) throw failure("aborted", { kind: "aborted" }, cause);
        if (isAppError(cause) && (cause.kind === "network" || cause.kind === "timeout")) {
          throw failure("network", { kind: "network" }, cause);
        }
        throw failure("session expired", { kind: "auth", status: 401 }, cause);
      }
    }
    assertReceiving();
    response = await send();
    assertReceiving(response);
  }

  const requestId = response.headers.get("X-Request-ID") ?? undefined;
  if (!response.ok || !(response.headers.get("Content-Type") ?? "").includes("event-stream")) {
    let parsed: unknown;
    try {
      const raw = await response.text();
      parsed = raw ? JSON.parse(raw) : undefined;
    } catch {
      // A body that is not JSON (a proxy's HTML page) is never echoed.
      parsed = undefined;
    }
    assertReceiving();
    if (response.ok) throw failure("not a stream", { kind: "server", status: response.status, requestId });
    throw failure(
      `HTTP ${String(response.status)}`,
      classifyPlaygroundRefusal(response.status, errorBodyOf(parsed), {
        requestId,
        retryAfter: retryAfterSeconds(response.headers.get("Retry-After")),
      }),
    );
  }

  const outcome: PlaygroundStreamOutcome = { content: "", finishReason: "", usage: {}, requestId };
  handlers.onOpen?.({ requestId });
  const reader = response.body?.getReader();
  if (!reader) return outcome;

  const decoder = new TextDecoder();
  let buffer = "";
  // Cancels only the browser's reading; what the model already produced was spent.
  const stopReading = (): void => {
    void reader.cancel().catch(() => undefined);
  };
  signal?.addEventListener("abort", stopReading, { once: true });
  try {
    assertReceiving();
    let finished = false;
    while (!finished) {
      const { done, value } = await reader.read();
      assertReceiving();
      if (done) break;
      // Normalised on the whole buffer so a CRLF split across two chunks still joins.
      buffer = (buffer + decoder.decode(value, { stream: true })).replace(/\r\n/gu, "\n");
      let separator = buffer.indexOf("\n\n");
      while (separator >= 0) {
        const block = buffer.slice(0, separator);
        buffer = buffer.slice(separator + 2);
        if (consumePlaygroundEvent(block, outcome, handlers)) {
          finished = true;
          break;
        }
        separator = buffer.indexOf("\n\n");
      }
    }
    if (!finished && buffer.trim() !== "") consumePlaygroundEvent(buffer, outcome, handlers);
    if (finished) stopReading();
  } catch (cause) {
    if (signal?.aborted) throw failure("aborted", { kind: "aborted" }, cause);
    if (isAppError(cause)) throw cause;
    throw failure("stream interrupted", { kind: "interrupted", requestId }, cause);
  } finally {
    signal?.removeEventListener("abort", stopReading);
    reader.releaseLock();
  }
  return outcome;
}
