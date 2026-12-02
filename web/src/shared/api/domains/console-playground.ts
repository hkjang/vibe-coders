import { z } from "zod";

import { operation, route } from "@/shared/api/endpoint-factory";
import type {
  GetMePlaygroundModelsData,
  GetMePlaygroundModelsResponse,
  PostMePlaygroundStreamData,
  UserConsolePlaygroundRequest,
} from "@/shared/api/generated";
import { consolePriceSchema } from "@/shared/api/domains/console-usage";
import { looseObject, orDefault } from "@/shared/api/loose";

// User console playground (docs/USER_CONSOLE_DESIGN.md §3.6). The chat itself runs
// under one of the caller's own keys on the server; the key secret never reaches the
// browser.

const text = orDefault(z.string(), "");

/** Why the caller cannot chat: no usable key of their own, or no key with `chat:completion`. */
export const playgroundBlockReasons = ["no_key", "scope_missing"] as const;
export type PlaygroundBlockReason = (typeof playgroundBlockReasons)[number];

export const playgroundModelSchema = looseObject({
  id: z.string(),
  provider: text,
  /** `null` when the unit price of the model is unknown. */
  price: orDefault(consolePriceSchema.nullable(), null),
  tags: orDefault(z.array(z.string()), []),
});
export type PlaygroundModel = z.output<typeof playgroundModelSchema>;

export const playgroundKeySchema = looseObject({ key_id: z.string(), name: text, prefix: text });
export type PlaygroundKey = z.output<typeof playgroundKeySchema>;

export const playgroundModelsSchema = looseObject({
  can_chat: orDefault(z.boolean(), false),
  /** Empty when `can_chat`; otherwise one of `playgroundBlockReasons`. */
  reason: text,
  models: orDefault(z.array(playgroundModelSchema), []),
  default_model: text,
  keys: orDefault(z.array(playgroundKeySchema), []),
});
export type PlaygroundModels = z.output<typeof playgroundModelsSchema>;

/** Limits the server applies to one stream request. */
export const playgroundLimits = { messages: 100, bodyBytes: 1024 * 1024 } as const;

/**
 * Body of `POST /me/playground/stream`:
 * `{ model, messages: [{ role, content }], system?, temperature?, top_p?, max_tokens?, key_id? }`.
 */
export type PlaygroundStreamRequest = UserConsolePlaygroundRequest;
export type PlaygroundMessage = PlaygroundStreamRequest["messages"][number];

/**
 * The stream answers server-sent events in the `/v1/chat/completions` format, so it is
 * read with a raw `fetch` rather than the JSON client. Errors before the stream starts
 * are JSON: 409 `playground_no_key`, 403 (scope), 404 (not the caller's key), 429.
 */
export const playgroundStreamPath = "/me/playground/stream" satisfies PostMePlaygroundStreamData["url"];

export const consolePlaygroundEndpoints = {
  models: operation<GetMePlaygroundModelsData, GetMePlaygroundModelsResponse>()(
    "GET",
    "/me/playground/models",
    playgroundModelsSchema,
  ),
  /** Navigation-only registration of the SSE route; no JSON body is parsed. */
  stream: route<PostMePlaygroundStreamData>()("POST", playgroundStreamPath),
} as const;
