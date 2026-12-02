import { useCallback, useEffect, useRef, useState } from "react";

import {
  playgroundLimits,
  type PlaygroundMessage,
  type PlaygroundStreamRequest,
} from "@/shared/api/domains/console-playground";

import {
  playgroundFailureOf,
  streamPlayground,
  type PlaygroundFailure,
  type PlaygroundStreamUsage,
} from "./playground-stream";

// The conversation lives in this hook's memory only. Prompts may be sensitive, so
// nothing here is written to localStorage, sessionStorage or the URL.

export interface TurnMetrics {
  model: string;
  latencyMs: number;
  /** Time to the first token; absent when no token arrived. */
  firstTokenMs?: number;
  usage: PlaygroundStreamUsage;
  requestId?: string;
  finishReason: string;
}

export interface ChatTurn {
  id: string;
  role: "user" | "assistant";
  content: string;
  /** Assistant turns only. */
  status?: "streaming" | "done" | "stopped" | "error";
  metrics?: TurnMetrics;
  failure?: PlaygroundFailure;
}

export interface ChatSettings {
  model: string;
  keyId: string;
  system: string;
  temperature: number;
  topP: number;
  maxTokens: number;
}

export const defaultChatSettings = {
  system: "",
  temperature: 0.7,
  topP: 1,
  maxTokens: 1024,
} as const satisfies Omit<ChatSettings, "model" | "keyId">;

export type TunableSettings = Omit<ChatSettings, "model" | "keyId">;

export function isDefaultSettings(settings: TunableSettings): boolean {
  return (
    settings.system === defaultChatSettings.system &&
    settings.temperature === defaultChatSettings.temperature &&
    settings.topP === defaultChatSettings.topP &&
    settings.maxTokens === defaultChatSettings.maxTokens
  );
}

export const chatSettingBounds = {
  temperature: { min: 0, max: 2, step: 0.1 },
  topP: { min: 0, max: 1, step: 0.05 },
  maxTokens: { min: 1, max: 32_000, step: 1 },
} as const;

/** Why a message cannot be sent before any request is made. */
export type SendRefusal = "too_many_messages" | "too_large";

let nextTurn = 0;
const turnId = (): string => `turn-${String(++nextTurn)}`;

/** The request body for a conversation; exported so tests pin the exact contract. */
export function playgroundRequest(
  turns: readonly ChatTurn[],
  settings: ChatSettings,
): PlaygroundStreamRequest {
  const messages: PlaygroundMessage[] = turns
    .filter((turn) => turn.content.trim() !== "")
    .map((turn) => ({ role: turn.role, content: turn.content }));
  const system = settings.system.trim();
  return {
    model: settings.model,
    messages,
    ...(system ? { system } : {}),
    temperature: settings.temperature,
    top_p: settings.topP,
    max_tokens: settings.maxTokens,
    ...(settings.keyId ? { key_id: settings.keyId } : {}),
  };
}

export function sendRefusal(body: PlaygroundStreamRequest): SendRefusal | undefined {
  if (body.messages.length > playgroundLimits.messages) return "too_many_messages";
  if (new TextEncoder().encode(JSON.stringify(body)).byteLength > playgroundLimits.bodyBytes)
    return "too_large";
  return undefined;
}

export interface PlaygroundChat {
  turns: readonly ChatTurn[];
  running: boolean;
  refusal: SendRefusal | undefined;
  /** Returns false when nothing was sent (already running, empty text, or refused). */
  send: (text: string, settings: ChatSettings) => boolean;
  stop: () => void;
  /** Asks again for the last answer, keeping the question that led to it. */
  regenerate: (settings: ChatSettings) => boolean;
  clear: () => void;
  dismissRefusal: () => void;
}

export function usePlaygroundChat(onFailure?: (failure: PlaygroundFailure) => void): PlaygroundChat {
  const [turns, setTurns] = useState<readonly ChatTurn[]>([]);
  const [running, setRunning] = useState(false);
  const [refusal, setRefusal] = useState<SendRefusal | undefined>();
  const controller = useRef<AbortController | undefined>(undefined);
  const flight = useRef(0);
  const mounted = useRef(false);
  const latestTurns = useRef(turns);
  const failureListener = useRef(onFailure);
  useEffect(() => {
    latestTurns.current = turns;
    failureListener.current = onFailure;
  });
  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
      flight.current += 1;
      controller.current?.abort();
    };
  }, []);

  const run = useCallback((history: readonly ChatTurn[], settings: ChatSettings): boolean => {
    const body = playgroundRequest(history, settings);
    const refused = sendRefusal(body);
    if (refused) {
      setRefusal(refused);
      return false;
    }
    setRefusal(undefined);
    const answerId = turnId();
    const current = ++flight.current;
    const abort = new AbortController();
    controller.current = abort;
    const startedAt = performance.now();
    let firstTokenMs: number | undefined;
    let usage: PlaygroundStreamUsage = {};
    let requestId: string | undefined;
    let pending = "";
    let frame: number | undefined;
    const owns = (): boolean => mounted.current && flight.current === current;
    const patch = (change: (turn: ChatTurn) => ChatTurn): void => {
      setTurns((previous) => previous.map((turn) => (turn.id === answerId ? change(turn) : turn)));
    };
    // Tokens arrive faster than the screen needs to paint; one update per frame.
    const flush = (): void => {
      frame = undefined;
      if (pending === "" || !owns()) return;
      const delta = pending;
      pending = "";
      patch((turn) => ({ ...turn, content: turn.content + delta }));
    };
    const settle = (): void => {
      if (frame !== undefined) window.cancelAnimationFrame(frame);
      flush();
    };
    const metrics = (finishReason: string): TurnMetrics => ({
      model: settings.model,
      latencyMs: Math.round(performance.now() - startedAt),
      firstTokenMs,
      usage,
      requestId,
      finishReason,
    });

    setTurns([...history, { id: answerId, role: "assistant", content: "", status: "streaming" }]);
    setRunning(true);
    void streamPlayground(
      body,
      {
        onOpen: (meta) => {
          requestId = meta.requestId;
        },
        onContent: (delta) => {
          if (!owns()) return;
          firstTokenMs ??= Math.round(performance.now() - startedAt);
          pending += delta;
          frame ??= window.requestAnimationFrame(flush);
        },
        onUsage: (value) => {
          usage = value;
        },
      },
      abort.signal,
    )
      .then((outcome) => {
        if (!owns()) return;
        settle();
        patch((turn) => ({ ...turn, status: "done", metrics: metrics(outcome.finishReason) }));
      })
      .catch((error: unknown) => {
        if (!owns()) return;
        settle();
        const failure = playgroundFailureOf(error);
        if (failure.kind === "aborted") {
          patch((turn) => ({ ...turn, status: "stopped", metrics: metrics("stopped") }));
          return;
        }
        patch((turn) => ({ ...turn, status: "error", failure }));
        failureListener.current?.(failure);
      })
      .finally(() => {
        if (!owns()) return;
        controller.current = undefined;
        setRunning(false);
      });
    return true;
  }, []);

  const send = useCallback(
    (text: string, settings: ChatSettings): boolean => {
      if (controller.current || text.trim() === "" || settings.model === "") return false;
      return run([...latestTurns.current, { id: turnId(), role: "user", content: text }], settings);
    },
    [run],
  );

  const regenerate = useCallback(
    (settings: ChatSettings): boolean => {
      if (controller.current || settings.model === "") return false;
      const history = [...latestTurns.current];
      while (history.at(-1)?.role === "assistant") history.pop();
      if (history.length === 0) return false;
      return run(history, settings);
    },
    [run],
  );

  const stop = useCallback((): void => {
    controller.current?.abort();
  }, []);

  const clear = useCallback((): void => {
    flight.current += 1;
    controller.current?.abort();
    controller.current = undefined;
    setRunning(false);
    setRefusal(undefined);
    setTurns([]);
  }, []);

  const dismissRefusal = useCallback((): void => setRefusal(undefined), []);

  return { turns, running, refusal, send, stop, regenerate, clear, dismissRefusal };
}
