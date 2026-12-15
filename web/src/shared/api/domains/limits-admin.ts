import { z } from "zod";

import { operation, type WithQuery } from "@/shared/api/endpoint-factory";
import type {
  GetAdminLimitsDefaultsData,
  GetAdminLimitsDefaultsResponse,
  GetAdminLimitsKeysData,
  GetAdminLimitsKeysIdData,
  GetAdminLimitsKeysIdResponse,
  GetAdminLimitsKeysResponse,
  GetAdminLimitsLiveData,
  GetAdminLimitsLiveResponse,
  GetAdminLimitsUsersData,
  GetAdminLimitsUsersIdData,
  GetAdminLimitsUsersIdResponse,
  GetAdminLimitsUsersResponse,
  LimitsBulkRequest,
  LimitsDefaultsWrite,
  LimitsTargetWrite,
  PostAdminLimitsBulkData,
  PostAdminLimitsBulkResponse,
  PutAdminLimitsDefaultsData,
  PutAdminLimitsDefaultsResponse,
  PutAdminLimitsKeysIdData,
  PutAdminLimitsKeysIdResponse,
  PutAdminLimitsUsersIdData,
  PutAdminLimitsUsersIdResponse,
} from "@/shared/api/generated";
import { looseObject, orDefault } from "@/shared/api/loose";

// Limit administration: spend limits and rate limits per user and per API key
// (docs/ADMIN_GUIDE.md "한도 관리"). The server documents every response as an open
// object, so these schemas are the contract the screen reads them by.

const text = orDefault(z.string(), "");
const count = orDefault(z.number(), 0);
const flag = orDefault(z.boolean(), false);
const strings = orDefault(z.array(z.string()), []);
const nullableInt = orDefault(z.number().nullable(), null);

/** Where an effective rate limit comes from. */
export const rateSources = ["default", "user", "api_key"] as const;
export type RateSource = (typeof rateSources)[number];

export const limitQuotaSchema = looseObject({
  id: z.string(),
  /** `user`, `api_key`, `team` or `global`. */
  scope: text,
  scope_value: text,
  scope_label: text,
  /** `daily` or `monthly`. */
  period: text,
  limit_tokens: count,
  limit_krw: count,
  used_tokens: count,
  used_krw: count,
  ratio: count,
  resets_at: text,
  /** The row's own quota (its form edits it) rather than an inherited one. */
  own: flag,
});
export type LimitQuota = z.output<typeof limitQuotaSchema>;

export const limitRateOverrideSchema = looseObject({
  /** `null` inherits; 0 is unlimited. */
  rpm: nullableInt,
  tpm: nullableInt,
  note: text,
  updated_by: text,
  updated_at: text,
});
export type LimitRateOverride = z.output<typeof limitRateOverrideSchema>;

export const limitRateSchema = looseObject({
  /** What one key is limited to per minute; 0 is unlimited. */
  rpm: count,
  tpm: count,
  rpm_source: orDefault(z.string(), "default"),
  tpm_source: orDefault(z.string(), "default"),
  /** The cap on all of a user's keys together; 0 when there is none. */
  user_rpm: count,
  user_tpm: count,
  /** What the row would be limited to without its own override. */
  inherited_rpm: count,
  inherited_tpm: count,
  override: orDefault(limitRateOverrideSchema.nullable(), null),
  current_rpm: count,
  current_tpm: count,
  throttled_24h: count,
});
export type LimitRate = z.output<typeof limitRateSchema>;

const emptyRate: LimitRate = {
  rpm: 0,
  tpm: 0,
  rpm_source: "default",
  tpm_source: "default",
  user_rpm: 0,
  user_tpm: 0,
  inherited_rpm: 0,
  inherited_tpm: 0,
  override: null,
  current_rpm: 0,
  current_tpm: 0,
  throttled_24h: 0,
};

export const limitUserInfoSchema = looseObject({
  id: z.string(),
  email: text,
  name: text,
  role: text,
  status: text,
  team_id: text,
  team_name: text,
});

export const limitUserRowSchema = looseObject({
  user: limitUserInfoSchema,
  key_count: count,
  month_spend_krw: count,
  quotas: orDefault(z.array(limitQuotaSchema), []),
  /** The highest quota ratio; `null` when no quota applies. */
  spend_ratio: orDefault(z.number().nullable(), null),
  rate_limit: orDefault(limitRateSchema, emptyRate),
});
export type LimitUserRow = z.output<typeof limitUserRowSchema>;

export const limitKeyInfoSchema = looseObject({
  id: z.string(),
  name: text,
  prefix: text,
  status: text,
  owner: text,
  team: text,
  team_name: text,
  user_id: text,
  user_email: text,
  user_name: text,
  /** Per-request cost ceiling; 0 is none. */
  budget_limit_krw: count,
  allowed_models: strings,
  denied_models: strings,
  expires_at: text,
  created_at: text,
});

export const limitKeyRowSchema = looseObject({
  key: limitKeyInfoSchema,
  month_spend_krw: count,
  quotas: orDefault(z.array(limitQuotaSchema), []),
  spend_ratio: orDefault(z.number().nullable(), null),
  rate_limit: orDefault(limitRateSchema, emptyRate),
});
export type LimitKeyRow = z.output<typeof limitKeyRowSchema>;

const rateDefaults = orDefault(looseObject({ key_rpm: count, key_tpm: count }), { key_rpm: 0, key_tpm: 0 });

function pageSchema<Row extends z.ZodType>(row: Row) {
  return looseObject({
    rows: orDefault(z.array(row), []),
    total: count,
    limit: count,
    offset: count,
    defaults: rateDefaults,
  });
}
export const limitUserPageSchema = pageSchema(limitUserRowSchema);
export type LimitUserPage = z.output<typeof limitUserPageSchema>;
export const limitKeyPageSchema = pageSchema(limitKeyRowSchema);
export type LimitKeyPage = z.output<typeof limitKeyPageSchema>;

export const limitQuotaValueSchema = looseObject({ limit_tokens: count, limit_krw: count, enabled: flag });
export type LimitQuotaValue = z.output<typeof limitQuotaValueSchema>;

/** A target's own, editable settings. */
export const limitOwnSchema = looseObject({
  daily: orDefault(limitQuotaValueSchema.nullable(), null),
  monthly: orDefault(limitQuotaValueSchema.nullable(), null),
  rate_override: orDefault(limitRateOverrideSchema.nullable(), null),
  budget_limit_krw: orDefault(z.number().nullable(), null),
});
export type LimitOwn = z.output<typeof limitOwnSchema>;

export const limitUserKeySchema = looseObject({ id: z.string(), name: text, team: text, status: text });
export type LimitUserKey = z.output<typeof limitUserKeySchema>;

export const limitUserDetailSchema = looseObject({
  id: z.string(),
  label: text,
  row: limitUserRowSchema,
  own: limitOwnSchema,
  revision: z.string(),
  defaults: rateDefaults,
  keys: orDefault(z.array(limitUserKeySchema), []),
});
export type LimitUserDetail = z.output<typeof limitUserDetailSchema>;

export const limitKeyDetailSchema = looseObject({
  id: z.string(),
  label: text,
  row: limitKeyRowSchema,
  own: limitOwnSchema,
  revision: z.string(),
  defaults: rateDefaults,
});
export type LimitKeyDetail = z.output<typeof limitKeyDetailSchema>;

export const limitBulkResultSchema = looseObject({
  dry_run: flag,
  scope: text,
  affected: count,
  changed: count,
  /** Targets a team admin may not change (preview only); the apply is then refused whole. */
  refused: count,
  targets: orDefault(
    z.array(
      looseObject({
        id: z.string(),
        label: text,
        changed: flag,
        before: limitOwnSchema,
        after: limitOwnSchema,
        refusal: orDefault(looseObject({ code: text, field: text, message: text }).nullable(), null),
      }),
    ),
    [],
  ),
});
export type LimitBulkResult = z.output<typeof limitBulkResultSchema>;

export const limitDefaultsSchema = looseObject({
  rate: orDefault(
    looseObject({ key_rpm: count, key_tpm: count, key_rpm_source: text, key_tpm_source: text }),
    { key_rpm: 0, key_tpm: 0, key_rpm_source: "", key_tpm_source: "" },
  ),
  own: limitOwnSchema,
  quotas: orDefault(z.array(limitQuotaSchema), []),
  revision: z.string(),
  users_without_override: count,
  overrides: orDefault(looseObject({ users: count, keys: count }), { users: 0, keys: 0 }),
  reload_interval_seconds: count,
});
export type LimitDefaults = z.output<typeof limitDefaultsSchema>;

/** Sorts the server accepts; a leading `-` orders descending. */
export const limitUserSorts = ["email", "name", "team", "keys", "spend", "throttled", "spend_ratio"] as const;
export const limitKeySorts = [
  "name",
  "owner",
  "team",
  "created_at",
  "spend",
  "throttled",
  "spend_ratio",
  "budget",
] as const;

const sortOf = (values: readonly string[]) =>
  z
    .string()
    .refine((value) => values.includes(value.replace(/^-/u, "")))
    .optional();

export const limitUserQuerySchema = z
  .object({
    q: z.string().max(200).optional(),
    team: z.string().max(256).optional(),
    sort: sortOf(limitUserSorts),
    limit: z.number().int().min(1).max(100).optional(),
    offset: z.number().int().min(0).optional(),
  })
  .strict();
export type LimitUserQuery = z.input<typeof limitUserQuerySchema>;

export const limitKeyQuerySchema = z
  .object({
    q: z.string().max(200).optional(),
    team: z.string().max(256).optional(),
    user: z.string().max(256).optional(),
    sort: sortOf(limitKeySorts),
    limit: z.number().int().min(1).max(100).optional(),
    offset: z.number().int().min(0).optional(),
  })
  .strict();
export type LimitKeyQuery = z.input<typeof limitKeyQuerySchema>;

// ── Live usage (GET /admin/limits/live) ─────────────────────────────────────

/** Windows the live view offers, in seconds. */
export const liveWindows = [60, 300, 900, 3600] as const;
export type LiveWindow = (typeof liveWindows)[number];
export const liveSorts = ["tokens", "requests", "throttled", "errors"] as const;
export type LiveSort = (typeof liveSorts)[number];

export const liveKeySchema = looseObject({
  id: z.string(),
  name: text,
  status: text,
  /** Send back with a suspension; empty for an identity that is not a managed key. */
  revision: text,
  registered: flag,
  rpm: count,
  tpm: count,
  requests: count,
  tokens: count,
  prompt_tokens: count,
  completion_tokens: count,
  errors: count,
  throttled: count,
  last_seen_at: text,
  /** The key's effective per-minute limits; 0 is unlimited. */
  limit_rpm: count,
  limit_tpm: count,
});
export type LiveKey = z.output<typeof liveKeySchema>;

export const liveGroupSchema = looseObject({
  /** `user:<id>`, or `key:<id>` for a key without a user. */
  id: z.string(),
  user_id: text,
  /** Masked by the server: the name and email never arrive in full. */
  label: text,
  team: text,
  rpm: count,
  tpm: count,
  requests: count,
  tokens: count,
  errors: count,
  throttled: count,
  token_share: count,
  limit_user_rpm: count,
  limit_user_tpm: count,
  keys: orDefault(z.array(liveKeySchema), []),
});
export type LiveGroup = z.output<typeof liveGroupSchema>;

export const liveUsageSchema = looseObject({
  generated_at: text,
  window_seconds: count,
  bucket_seconds: orDefault(z.number(), 10),
  until: text,
  latest_at: text,
  instances: count,
  sort: text,
  totals: orDefault(
    looseObject({
      rpm: count,
      tpm: count,
      requests: count,
      tokens: count,
      errors: count,
      throttled: count,
      active_groups: count,
      active_keys: count,
    }),
    { rpm: 0, tpm: 0, requests: 0, tokens: 0, errors: 0, throttled: 0, active_groups: 0, active_keys: 0 },
  ),
  groups: orDefault(z.array(liveGroupSchema), []),
  collector: orDefault(
    looseObject({
      enabled: flag,
      instance: text,
      dropped_events: count,
      dropped_rows: count,
      failed_rows: count,
      last_flush_at: text,
    }),
    { enabled: false, instance: "", dropped_events: 0, dropped_rows: 0, failed_rows: 0, last_flush_at: "" },
  ),
});
export type LiveUsage = z.output<typeof liveUsageSchema>;

export const liveQuerySchema = z
  .object({
    window: z.union([z.literal(60), z.literal(300), z.literal(900), z.literal(3600)]).optional(),
    sort: z.enum(liveSorts).optional(),
    limit: z.number().int().min(1).max(100).optional(),
  })
  .strict();
export type LiveQuery = z.input<typeof liveQuerySchema>;

export type LimitTargetWrite = LimitsTargetWrite;
export type LimitBulkRequest = LimitsBulkRequest;
export type LimitDefaultsWrite = LimitsDefaultsWrite;

/** Values the server accepts. */
export const limitBounds = {
  tokens: 1_000_000_000_000_000,
  krw: 1_000_000_000_000,
  rpm: 10_000_000,
  tpm: 10_000_000_000,
  bulk: 500,
  note: 500,
} as const;

export const limitsAdminEndpoints = {
  users: operation<WithQuery<GetAdminLimitsUsersData, LimitUserQuery>, GetAdminLimitsUsersResponse>()(
    "GET",
    "/admin/limits/users",
    limitUserPageSchema,
    limitUserQuerySchema,
  ),
  keys: operation<WithQuery<GetAdminLimitsKeysData, LimitKeyQuery>, GetAdminLimitsKeysResponse>()(
    "GET",
    "/admin/limits/keys",
    limitKeyPageSchema,
    limitKeyQuerySchema,
  ),
  /** Bind `{id}` with `withPathParams`. */
  user: operation<GetAdminLimitsUsersIdData, GetAdminLimitsUsersIdResponse>()(
    "GET",
    "/admin/limits/users/{id}",
    limitUserDetailSchema,
  ),
  userUpdate: operation<PutAdminLimitsUsersIdData, PutAdminLimitsUsersIdResponse>()(
    "PUT",
    "/admin/limits/users/{id}",
    limitUserDetailSchema,
  ),
  key: operation<GetAdminLimitsKeysIdData, GetAdminLimitsKeysIdResponse>()(
    "GET",
    "/admin/limits/keys/{id}",
    limitKeyDetailSchema,
  ),
  keyUpdate: operation<PutAdminLimitsKeysIdData, PutAdminLimitsKeysIdResponse>()(
    "PUT",
    "/admin/limits/keys/{id}",
    limitKeyDetailSchema,
  ),
  bulk: operation<PostAdminLimitsBulkData, PostAdminLimitsBulkResponse>()(
    "POST",
    "/admin/limits/bulk",
    limitBulkResultSchema,
  ),
  live: operation<WithQuery<GetAdminLimitsLiveData, LiveQuery>, GetAdminLimitsLiveResponse>()(
    "GET",
    "/admin/limits/live",
    liveUsageSchema,
    liveQuerySchema,
  ),
  defaults: operation<GetAdminLimitsDefaultsData, GetAdminLimitsDefaultsResponse>()(
    "GET",
    "/admin/limits/defaults",
    limitDefaultsSchema,
  ),
  defaultsUpdate: operation<PutAdminLimitsDefaultsData, PutAdminLimitsDefaultsResponse>()(
    "PUT",
    "/admin/limits/defaults",
    limitDefaultsSchema,
  ),
};
