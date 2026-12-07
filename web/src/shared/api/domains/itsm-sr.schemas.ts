import { z } from "zod";

import { looseObject, orDefault } from "@/shared/api/loose";

// ITSM SR (service request) checks at API key issuance (docs/ADMIN_GUIDE.md "ITSM SR 연동").
// The administrator decides whether an SR number is required, how the gateway confirms it
// with the ITSM, and which values of the ITSM answer are recorded on, and applied to, the
// key. Enumerations stay plain strings here: a value a newer server adds must not turn the
// whole screen into a contract failure; the screens label unknown values generically.

const text = orDefault(z.string(), "");
const flag = orDefault(z.boolean(), false);
const count = orDefault(z.number(), 0);
const strings = orDefault(z.array(z.string()), []);

/** Issue routes an SR can be required on. */
export const srRoutes = ["admin_console", "self_service", "service_account", "api"] as const;
export type SrRoute = (typeof srRoutes)[number];

export const srFieldTypes = ["string", "number", "boolean", "list"] as const;
export type SrFieldType = (typeof srFieldTypes)[number];

export const srApplyTargets = [
  "none",
  "rpm",
  "tpm",
  "daily_tokens",
  "monthly_tokens",
  "daily_krw",
  "monthly_krw",
  "budget_krw",
  "scopes",
  "allowed_models",
  "expires_at",
  "expires_in_days",
] as const;
export type SrApplyTarget = (typeof srApplyTargets)[number];

/** What a key is narrowed to by its SR (every item is optional). */
export const srAppliedSchema = looseObject({
  rpm: z.number().nullish(),
  tpm: z.number().nullish(),
  daily_tokens: z.number().nullish(),
  monthly_tokens: z.number().nullish(),
  daily_krw: z.number().nullish(),
  monthly_krw: z.number().nullish(),
  budget_krw: z.number().nullish(),
  scopes: z.array(z.string()).nullish(),
  allowed_models: z.array(z.string()).nullish(),
  expires_at: z.string().nullish(),
});
export type SrApplied = z.output<typeof srAppliedSchema>;
export const emptySrApplied: SrApplied = {};

/** A return field value as recorded on a key. */
export const srCapturedFieldSchema = looseObject({
  key: text,
  label: text,
  value: z.unknown(),
});
export type SrCapturedField = z.output<typeof srCapturedFieldSchema>;

/** A return field value as read by a check, with what it applies to and why it failed. */
export const srCheckFieldSchema = looseObject({
  key: text,
  label: text,
  value: z.unknown(),
  apply: text,
  error: text,
});
export type SrCheckField = z.output<typeof srCheckFieldSchema>;

/** The issue screens' view of the configuration (`sr_policy` of GET /me/keys and /admin/api-keys). */
export const srPolicySchema = looseObject({
  /** Whether this caller must enter an SR on this screen's route. */
  required: flag,
  required_routes: strings,
  label: text,
  placeholder: text,
  help_text: text,
  pattern: text,
  verify_enabled: flag,
  unique_active: flag,
  fields: orDefault(z.array(looseObject({ key: text, label: text, apply: text })), []),
});
export type SrPolicy = z.output<typeof srPolicySchema>;

/** POST /me/keys/sr-check, /admin/api-keys/sr-check: what issuing with this SR would do. */
export const srCheckResultSchema = looseObject({
  sr_number: text,
  /** verified | not_checked | rejected | unavailable | invalid_response | field_error */
  outcome: text,
  /** Whether issuing with this SR now would pass. */
  issuable: flag,
  /** The status the key would record: verified | not_verified | check_unavailable | "". */
  status: text,
  message: text,
  fields: orDefault(z.array(srCheckFieldSchema), []),
  applied: orDefault(srAppliedSchema, emptySrApplied),
});
export type SrCheckResult = z.output<typeof srCheckResultSchema>;

/** POST /admin/itsm-sr/test: a check plus what was sent and received. */
export const itsmSrTestResultSchema = srCheckResultSchema.extend({
  /** The gateway's own explanation of an unavailable or unreadable answer. */
  detail: text,
  request_url: text,
  http_status: count,
  latency_ms: count,
  response_preview: text,
});
export type ItsmSrTestResult = z.output<typeof itsmSrTestResultSchema>;

/** The `sr` of a 201 key issue response; null when the key was issued without an SR. */
export const issuedSrSchema = looseObject({
  number: text,
  status: text,
  checked_at: text,
  fields: orDefault(z.array(srCapturedFieldSchema), []),
  applied: orDefault(srAppliedSchema, emptySrApplied),
  message: text,
});
export type IssuedSr = z.output<typeof issuedSrSchema>;

export const itsmSrFieldSchema = looseObject({
  key: text,
  label: text,
  path: text,
  type: orDefault(z.string(), "string"),
  required: flag,
  apply: orDefault(z.string(), "none"),
  value_map: orDefault(z.record(z.string(), z.string()), {}),
});
export type ItsmSrField = z.output<typeof itsmSrFieldSchema>;

const authDefaults = { enabled: false, header: "Authorization", scheme: "Bearer", key_set: false };
export const itsmSrAuthSchema = looseObject({
  enabled: flag,
  header: orDefault(z.string(), authDefaults.header),
  scheme: orDefault(z.string(), authDefaults.scheme),
  /** Response only: a key is stored. The key itself is never sent to the browser. */
  key_set: flag,
});

const verifyDefaults = {
  enabled: false,
  url: "",
  method: "GET",
  sr_param: "sr_id",
  send_requester: false,
  timeout_ms: 5000,
  result_path: "result",
  message_path: "message",
  on_error: "reject",
  auth: authDefaults,
};
export const itsmSrVerifySchema = looseObject({
  enabled: flag,
  url: text,
  method: orDefault(z.string(), verifyDefaults.method),
  sr_param: orDefault(z.string(), verifyDefaults.sr_param),
  send_requester: flag,
  timeout_ms: orDefault(z.number(), verifyDefaults.timeout_ms),
  result_path: orDefault(z.string(), verifyDefaults.result_path),
  message_path: text,
  on_error: orDefault(z.string(), verifyDefaults.on_error),
  auth: orDefault(itsmSrAuthSchema, authDefaults),
});

export const itsmSrConfigSchema = looseObject({
  required: orDefault(z.boolean(), true),
  routes: orDefault(z.array(z.string()), [...srRoutes]),
  label: orDefault(z.string(), "ITSM SR 번호"),
  placeholder: text,
  help_text: text,
  pattern: text,
  unique_active: flag,
  verify: orDefault(itsmSrVerifySchema, verifyDefaults),
  fields: orDefault(z.array(itsmSrFieldSchema), []),
});
export type ItsmSrConfig = z.output<typeof itsmSrConfigSchema>;

/** GET and PUT /admin/itsm-sr/config. */
export const itsmSrConfigResponseSchema = looseObject({
  config: itsmSrConfigSchema,
  /** 0 until the first save. */
  version: count,
  /** `default` until an administrator saves, then `db`. */
  source: text,
  updated_by: text,
  updated_at: text,
});
export type ItsmSrConfigResponse = z.output<typeof itsmSrConfigResponseSchema>;

/** The configuration as written (`auth.key_set` is ignored by the server). */
export interface ItsmSrConfigWrite {
  required: boolean;
  routes: string[];
  label: string;
  placeholder: string;
  help_text: string;
  pattern: string;
  unique_active: boolean;
  verify: {
    enabled: boolean;
    url: string;
    method: string;
    sr_param: string;
    send_requester: boolean;
    timeout_ms: number;
    result_path: string;
    message_path: string;
    on_error: string;
    auth: { enabled: boolean; header: string; scheme: string };
  };
  fields: Array<{
    key: string;
    label: string;
    path: string;
    type: string;
    required: boolean;
    apply: string;
    value_map?: Record<string, string>;
  }>;
}

export interface ItsmSrConfigSaveBody {
  config: ItsmSrConfigWrite;
  expected_version: number;
  /** Omitted keeps the stored key, "" clears it, a value replaces it. */
  auth_key?: string;
}

export interface ItsmSrTestBody {
  sr_number: string;
  /** An unsaved draft; omitted tests the saved configuration. */
  config?: ItsmSrConfigWrite;
  /** A new key for the draft; omitted uses the stored key. */
  auth_key?: string;
}

export interface SrCheckBody {
  sr_number: string;
  name?: string;
  /** The scopes the key would ask for, so the check can show their overlap with the SR's. */
  scopes?: readonly string[];
}

export interface AdminSrCheckBody extends SrCheckBody {
  user_id?: string;
  role?: string;
  service_account_id?: string;
}
