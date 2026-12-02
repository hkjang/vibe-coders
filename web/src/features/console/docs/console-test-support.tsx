import type { ReactNode } from "react";

import { FeatureAccessContext } from "@/shared/feature-access/context";
import { usePreferences } from "@/shared/stores/preferences";
import { UnsavedChangesProvider } from "@/shared/unsaved/UnsavedChangesProvider";
import { renderScreen } from "@/test/render";

import { ConsoleLocationProbe } from "./ConsoleLocationProbe";

// Test-only helpers of the user console screens. Never imported by a screen.

/** Mounts a screen as its route does: owned by `featureId`, with the unsaved-changes guard. */
export function renderConsole(
  ui: ReactNode,
  featureId: string,
  options: { route?: string; readOnly?: boolean } = {},
) {
  return renderScreen(
    <FeatureAccessContext.Provider
      value={{ featureId, readOnly: options.readOnly ?? false, permitted: true }}
    >
      <UnsavedChangesProvider>
        {ui}
        <ConsoleLocationProbe />
      </UnsavedChangesProvider>
    </FeatureAccessContext.Provider>,
    { route: options.route },
  );
}

/** The address the screen is at, e.g. "/console/notices?notice=n1". */
export function currentAddress(): string {
  return document.querySelector('[data-testid="location"]')?.textContent ?? "";
}

export function useEnglish(): void {
  usePreferences.setState({ language: "en" });
}

export function useKorean(): void {
  usePreferences.setState({ language: "ko" });
}

/** A server-sent-events response whose chunks the test releases one by one. */
export function controlledStream(headers: Record<string, string> = {}) {
  let controller!: ReadableStreamDefaultController<Uint8Array>;
  let cancelled = false;
  const body = new ReadableStream<Uint8Array>({
    start(value) {
      controller = value;
    },
    cancel() {
      cancelled = true;
    },
  });
  const encoder = new TextEncoder();
  return {
    response: new Response(body, {
      headers: { "Content-Type": "text/event-stream", "X-Request-ID": "req_stream_1", ...headers },
    }),
    /** Raw bytes, so a test can split an event anywhere. */
    raw: (text: string) => controller.enqueue(encoder.encode(text)),
    token: (content: string) =>
      controller.enqueue(
        encoder.encode(`data: ${JSON.stringify({ choices: [{ delta: { content } }] })}\n\n`),
      ),
    usage: (prompt: number, completion: number) =>
      controller.enqueue(
        encoder.encode(
          `data: ${JSON.stringify({
            choices: [],
            usage: {
              prompt_tokens: prompt,
              completion_tokens: completion,
              total_tokens: prompt + completion,
            },
          })}\n\n`,
        ),
      ),
    done: () => {
      controller.enqueue(encoder.encode("data: [DONE]\n\n"));
      controller.close();
    },
    close: () => controller.close(),
    fail: (cause: unknown) => controller.error(cause),
    get cancelled() {
      return cancelled;
    },
  };
}

export function jsonResponse(body: unknown, status: number, headers: Record<string, string> = {}): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json", ...headers },
  });
}
