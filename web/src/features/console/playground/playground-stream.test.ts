import { afterEach, describe, expect, it, vi } from "vitest";

import { controlledStream, jsonResponse } from "@/features/console/docs/console-test-support";
import { apiClient } from "@/shared/api/client";
import { tokenStore } from "@/shared/auth/token-store";

import { playgroundFailureOf, retryAfterSeconds, streamPlayground } from "./playground-stream";

const originalFetch = globalThis.fetch;
afterEach(() => {
  globalThis.fetch = originalFetch;
  tokenStore.clearAll();
  vi.restoreAllMocks();
});

const body = { model: "public-model", messages: [{ role: "user" as const, content: "안녕" }] };

async function failureOf(run: Promise<unknown>) {
  try {
    await run;
  } catch (error) {
    return playgroundFailureOf(error);
  }
  throw new Error("expected a failure");
}

describe("플레이그라운드 스트림 전송", () => {
  it("세션 헤더와 JSON 본문으로 POST /me/playground/stream 을 보낸다", async () => {
    tokenStore.saveTokens({ access_token: "access-1", refresh_token: "refresh-1" });
    const stream = controlledStream();
    const fetch = vi.fn<(input: RequestInfo | URL, init?: RequestInit) => Promise<Response>>(
      async () => stream.response,
    );
    globalThis.fetch = fetch;
    const run = streamPlayground({ ...body, temperature: 0.7, key_id: "key_1" });
    stream.done();
    await run;
    const [path, init] = fetch.mock.calls[0] ?? [];
    expect(path).toBe("/me/playground/stream");
    expect(init?.method).toBe("POST");
    expect(init?.credentials).toBe("same-origin");
    const headers = new Headers(init?.headers);
    expect(headers.get("Authorization")).toBe("Bearer access-1");
    expect(headers.get("Accept")).toBe("text/event-stream");
    expect(headers.get("Content-Type")).toBe("application/json");
    expect(headers.get("X-Vibe-UI")).toBe("app");
    expect(headers.get("X-Vibe-UI-Version")).toBe("test");
    expect(headers.get("X-Vibe-Route")).toBe("my.playground");
    expect(JSON.parse(String(init?.body))).toEqual({ ...body, temperature: 0.7, key_id: "key_1" });
  });

  it("청크가 이벤트 중간에서 잘려도 토큰을 순서대로 모으고 usage 와 [DONE] 을 읽는다", async () => {
    const stream = controlledStream();
    globalThis.fetch = vi.fn(async () => stream.response);
    const tokens: string[] = [];
    const usage = vi.fn();
    const opened = vi.fn();
    const run = streamPlayground(body, {
      onContent: (delta) => tokens.push(delta),
      onUsage: usage,
      onOpen: opened,
    });
    const first = `data: ${JSON.stringify({ choices: [{ delta: { content: "안녕" } }] })}\n\n`;
    stream.raw(first.slice(0, 11));
    stream.raw(first.slice(11));
    // Two events in one chunk, the second one split across the boundary, with CRLF.
    stream.raw(
      `data: ${JSON.stringify({ choices: [{ delta: { content: "하세" } }] })}\r\n\r\ndata: {"choices":[{"de`,
    );
    stream.raw(`lta":{"content":"요"},"finish_reason":"stop"}]}\r`);
    stream.raw(`\n\r\n: keep-alive comment\n\n`);
    stream.usage(12, 5);
    stream.raw("data: [DONE]\n\n");
    // Anything after [DONE] is not part of the answer.
    stream.token("무시");
    stream.close();
    const outcome = await run;
    expect(tokens).toEqual(["안녕", "하세", "요"]);
    expect(outcome.content).toBe("안녕하세요");
    expect(outcome.finishReason).toBe("stop");
    expect(outcome.usage).toEqual({ promptTokens: 12, completionTokens: 5, totalTokens: 17 });
    expect(outcome.requestId).toBe("req_stream_1");
    expect(opened).toHaveBeenCalledWith({ requestId: "req_stream_1" });
    expect(usage).toHaveBeenCalledTimes(1);
  });

  it("[DONE] 없이 끝난 스트림도 남은 버퍼까지 읽는다", async () => {
    const stream = controlledStream();
    globalThis.fetch = vi.fn(async () => stream.response);
    const run = streamPlayground(body);
    stream.raw(`data: ${JSON.stringify({ choices: [{ delta: { content: "끝" } }] })}`);
    stream.close();
    expect((await run).content).toBe("끝");
  });

  it("스트림 안의 오류 이벤트는 받은 내용을 전달한 뒤 중단으로 알린다", async () => {
    const stream = controlledStream();
    globalThis.fetch = vi.fn(async () => stream.response);
    const tokens: string[] = [];
    const run = streamPlayground(body, { onContent: (delta) => tokens.push(delta) });
    stream.token("부분");
    stream.raw(
      `event: error\ndata: ${JSON.stringify({ error: { message: "upstream closed", code: "upstream_error" } })}\n\n`,
    );
    const failure = await failureOf(run);
    expect(tokens).toEqual(["부분"]);
    expect(failure).toMatchObject({ kind: "interrupted", code: "upstream_error", requestId: "req_stream_1" });
  });

  it("응답 검사에서 막힌 스트림 오류는 서버 설명과 함께 차단으로 알린다", async () => {
    const stream = controlledStream();
    globalThis.fetch = vi.fn(async () => stream.response);
    const run = streamPlayground(body);
    stream.raw(
      `data: ${JSON.stringify({ error: { message: "Response blocked by DLP policy", code: "dlp_response_blocked" } })}\n\n`,
    );
    expect(await failureOf(run)).toMatchObject({
      kind: "blocked",
      serverMessage: "Response blocked by DLP policy",
    });
  });

  it("중지하면 읽기를 취소하고 aborted 로 끝난다", async () => {
    const stream = controlledStream();
    globalThis.fetch = vi.fn(async () => stream.response);
    const controller = new AbortController();
    const tokens: string[] = [];
    const run = streamPlayground(
      body,
      {
        onContent: (delta) => {
          tokens.push(delta);
          controller.abort();
        },
      },
      controller.signal,
    );
    stream.token("부분 응답");
    expect(await failureOf(run)).toEqual({ kind: "aborted" });
    expect(tokens).toEqual(["부분 응답"]);
    expect(stream.cancelled).toBe(true);
    expect(stream.response.body?.locked).toBe(false);
  });

  it("이미 중지된 신호로는 요청을 보내지 않는다", async () => {
    const fetch = vi.fn();
    globalThis.fetch = fetch;
    const controller = new AbortController();
    controller.abort();
    expect(await failureOf(streamPlayground(body, {}, controller.signal))).toEqual({ kind: "aborted" });
    expect(fetch).not.toHaveBeenCalled();
  });

  it("연결이 끊기면 network, 읽는 도중 끊기면 interrupted 로 구분한다", async () => {
    globalThis.fetch = vi.fn(async () => {
      throw new TypeError("Failed to fetch");
    });
    expect(await failureOf(streamPlayground(body))).toEqual({ kind: "network" });

    const stream = controlledStream();
    globalThis.fetch = vi.fn(async () => stream.response);
    const run = streamPlayground(body);
    stream.token("부분");
    stream.fail(new TypeError("network error"));
    expect(await failureOf(run)).toMatchObject({ kind: "interrupted", requestId: "req_stream_1" });
  });

  it.each([
    [409, { error: { message: "no usable key", code: "playground_no_key" } }, {}, { kind: "no_key" }],
    [
      403,
      { error: { message: "the API key lacks the chat:completion scope", code: "scope_missing" } },
      {},
      { kind: "scope" },
    ],
    [403, { error: { message: "scope is required", code: "scope_denied" } }, {}, { kind: "scope" }],
    [
      403,
      {
        error: {
          message: "the playground requires a signed-in session",
          code: "playground_session_required",
        },
      },
      {},
      { kind: "session_required" },
    ],
    [
      403,
      { error: { message: "the API key is not allowed from this address", code: "ip_denied" } },
      {},
      { kind: "blocked", serverMessage: "the API key is not allowed from this address" },
    ],
    [
      403,
      { error: { message: "model is not allowed by auth policy", code: "model_denied" } },
      {},
      { kind: "blocked", serverMessage: "model is not allowed by auth policy" },
    ],
    [404, { error: { message: "key not found", code: "key_not_found" } }, {}, { kind: "key_not_found" }],
    [
      429,
      { error: { message: "rate limit exceeded", code: "rate_limit_exceeded" } },
      { "Retry-After": "17" },
      { kind: "rate_limited", retryAfterSeconds: 17 },
    ],
    [
      429,
      { error: { message: "quota exceeded: daily token quota", type: "quota_error", code: "daily_tokens" } },
      {},
      { kind: "blocked", serverMessage: "quota exceeded: daily token quota" },
    ],
    [
      400,
      {
        error: {
          message: "Request content blocked due to DLP policy violations",
          code: "dlp_request_blocked",
        },
      },
      {},
      { kind: "blocked", serverMessage: "Request content blocked due to DLP policy violations" },
    ],
    [400, { error: { message: "max_tokens is too large", code: "invalid_body" } }, {}, { kind: "invalid" }],
    [502, { error: { message: "dial tcp 10.0.0.1: refused", code: "upstream" } }, {}, { kind: "server" }],
  ] as const)("HTTP %i 오류 본문을 실패 종류로 옮긴다", async (status, payload, headers, expected) => {
    globalThis.fetch = vi.fn(async () =>
      jsonResponse(payload, status, { "X-Request-ID": "req_err", ...headers }),
    );
    const failure = await failureOf(streamPlayground(body));
    expect(failure).toMatchObject({ ...expected, status, requestId: "req_err" });
  });

  it("5xx 의 서버 원문과 JSON 이 아닌 본문은 전달하지 않는다", async () => {
    globalThis.fetch = vi.fn(async () => jsonResponse({ error: { message: "dial tcp 10.0.0.1" } }, 500));
    expect((await failureOf(streamPlayground(body))).serverMessage).toBeUndefined();
    globalThis.fetch = vi.fn(
      async () =>
        new Response("<html>bad gateway</html>", { status: 400, headers: { "Content-Type": "text/html" } }),
    );
    expect(await failureOf(streamPlayground(body))).toMatchObject({
      kind: "invalid",
      serverMessage: undefined,
    });
  });

  it("200 인데 이벤트 스트림이 아니면 서버 오류로 본다", async () => {
    globalThis.fetch = vi.fn(async () => jsonResponse({ ok: true }, 200));
    expect(await failureOf(streamPlayground(body))).toMatchObject({ kind: "server" });
  });

  it("401 이면 JSON 클라이언트의 갱신을 거쳐 새 토큰으로 한 번 다시 보낸다", async () => {
    tokenStore.saveTokens({ access_token: "expired", refresh_token: "refresh-1" });
    const stream = controlledStream();
    const seen: Array<string | null> = [];
    globalThis.fetch = vi.fn(async (_input: RequestInfo | URL, init?: RequestInit) => {
      seen.push(new Headers(init?.headers).get("Authorization"));
      return seen.length === 1 ? jsonResponse({ error: { message: "expired" } }, 401) : stream.response;
    });
    const renew = vi.spyOn(apiClient, "request").mockImplementation(async () => {
      tokenStore.saveTokens({ access_token: "renewed", refresh_token: "refresh-2" });
      return { can_chat: true, reason: "", models: [], default_model: "", keys: [] } as never;
    });
    const run = streamPlayground(body);
    await vi.waitFor(() => expect(seen).toHaveLength(2));
    stream.token("다시");
    stream.done();
    expect((await run).content).toBe("다시");
    expect(renew).toHaveBeenCalledTimes(1);
    expect(seen).toEqual(["Bearer expired", "Bearer renewed"]);
  });

  it("갱신에 실패한 401 과 갱신 수단이 없는 401 은 로그인 만료로 알린다", async () => {
    tokenStore.saveTokens({ access_token: "expired", refresh_token: "refresh-1" });
    const fetch = vi.fn(async () => jsonResponse({ error: { message: "expired" } }, 401));
    globalThis.fetch = fetch;
    vi.spyOn(apiClient, "request").mockRejectedValue(new Error("refresh failed"));
    expect(await failureOf(streamPlayground(body))).toMatchObject({ kind: "auth", status: 401 });
    expect(fetch).toHaveBeenCalledTimes(1);

    tokenStore.clearAll();
    expect(await failureOf(streamPlayground(body))).toMatchObject({ kind: "auth", status: 401 });
  });

  it("Retry-After 는 초와 HTTP 날짜를 모두 읽는다", () => {
    expect(retryAfterSeconds("30")).toBe(30);
    expect(retryAfterSeconds("1.2")).toBe(2);
    expect(retryAfterSeconds("Wed, 02 Dec 2026 00:00:10 GMT", Date.parse("2026-12-02T00:00:00Z"))).toBe(10);
    expect(retryAfterSeconds("soon")).toBeUndefined();
    expect(retryAfterSeconds(null)).toBeUndefined();
  });
});
