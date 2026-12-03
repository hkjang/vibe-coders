import { z } from "zod";

import { operation, type WithQuery } from "@/shared/api/endpoint-factory";
import type {
  GetMeCapacityData,
  GetMeCapacityResponse,
  GetMeLimitsData,
  GetMeLimitsResponse,
  GetMeLogsData,
  GetMeLogsResponse,
  GetMeRateLimitsData,
  GetMeRateLimitsResponse,
  GetMeUsageData,
  GetMeUsageResponse,
} from "@/shared/api/generated";
import { looseObject, orDefault } from "@/shared/api/loose";

// User console reads about the caller's own usage (docs/USER_CONSOLE_DESIGN.md §3.1–3.5).
// The server documents every response as an open object, so these schemas are the
// contract the screens read them by: a missing field falls back to an empty value and
// an unknown enum value stays a string, so one new server value never blanks a panel.
// Amounts are KRW, tokens are integers, and a value the server does not know is `null`.

const text = orDefault(z.string(), "");
const count = orDefault(z.number(), 0);
const flag = orDefault(z.boolean(), false);
const nullableNumber = orDefault(z.number().nullable(), null);
const strings = orDefault(z.array(z.string()), []);

/** The longest period, in days, any console read accepts. */
export const consoleMaxDays = 90;
/** The largest page of `/me/logs`. */
export const consoleLogsMaxLimit = 200;
/** The longest window, in hours, `/me/capacity` accepts. */
export const consoleMaxCapacityHours = 168;

// ── Usage ───────────────────────────────────────────────────────────────────

export const consolePriceSchema = looseObject({
  input_krw_per_1m: count,
  output_krw_per_1m: count,
  cached_input_krw_per_1m: count,
});
export type ConsolePrice = z.output<typeof consolePriceSchema>;
/** `null` when the unit price of the model is unknown. */
const price = orDefault(consolePriceSchema.nullable(), null);

export const consoleUsageTotalsSchema = looseObject({
  requests: count,
  errors: count,
  input_tokens: count,
  output_tokens: count,
  cached_tokens: count,
  reasoning_tokens: count,
  total_tokens: count,
  cost_krw: count,
  /** `cached_tokens / input_tokens`; `null` when there was no input. */
  cache_hit_rate: nullableNumber,
  avg_latency_ms: count,
});
export type ConsoleUsageTotals = z.output<typeof consoleUsageTotalsSchema>;

const emptyTotals: ConsoleUsageTotals = {
  requests: 0,
  errors: 0,
  input_tokens: 0,
  output_tokens: 0,
  cached_tokens: 0,
  reasoning_tokens: 0,
  total_tokens: 0,
  cost_krw: 0,
  cache_hit_rate: null,
  avg_latency_ms: 0,
};

export const consoleUsagePeriodSchema = looseObject({
  from: text,
  to: text,
  days: count,
  timezone: orDefault(z.string(), "Asia/Seoul"),
  prev_from: text,
  prev_to: text,
});

export const consoleUsageDaySchema = looseObject({
  day: z.string(),
  requests: count,
  errors: count,
  input_tokens: count,
  output_tokens: count,
  cached_tokens: count,
  cost_krw: count,
});
export type ConsoleUsageDay = z.output<typeof consoleUsageDaySchema>;

export const consoleUsageModelSchema = looseObject({
  model: z.string(),
  provider: text,
  requests: count,
  errors: count,
  input_tokens: count,
  output_tokens: count,
  cached_tokens: count,
  total_tokens: count,
  cost_krw: count,
  avg_latency_ms: count,
  first_used_at: text,
  last_used_at: text,
  price,
});
export type ConsoleUsageModel = z.output<typeof consoleUsageModelSchema>;

export const consoleUsageKeySchema = looseObject({
  key_id: z.string(),
  name: text,
  prefix: text,
  requests: count,
  total_tokens: count,
  cost_krw: count,
  last_used_at: text,
});
export type ConsoleUsageKey = z.output<typeof consoleUsageKeySchema>;

/** One day of one model; the server keeps the eight most expensive models and sums the rest as `기타`. */
export const consoleUsageDayModelSchema = looseObject({
  day: z.string(),
  model: z.string(),
  requests: count,
  total_tokens: count,
  cost_krw: count,
});
export type ConsoleUsageDayModel = z.output<typeof consoleUsageDayModelSchema>;

export const consoleUsageSchema = looseObject({
  period: orDefault(consoleUsagePeriodSchema, {
    from: "",
    to: "",
    days: 0,
    timezone: "Asia/Seoul",
    prev_from: "",
    prev_to: "",
  }),
  has_keys: flag,
  totals: orDefault(consoleUsageTotalsSchema, emptyTotals),
  previous: orDefault(consoleUsageTotalsSchema, emptyTotals),
  by_day: orDefault(z.array(consoleUsageDaySchema), []),
  by_model: orDefault(z.array(consoleUsageModelSchema), []),
  by_key: orDefault(z.array(consoleUsageKeySchema), []),
  by_day_model: orDefault(z.array(consoleUsageDayModelSchema), []),
});
export type ConsoleUsage = z.output<typeof consoleUsageSchema>;

export const consoleUsageQuerySchema = z
  .object({
    days: z.number().int().min(1).max(consoleMaxDays).optional(),
    model: z.string().max(160).optional(),
    key_id: z.string().max(128).optional(),
  })
  .strict();
export type ConsoleUsageQuery = z.input<typeof consoleUsageQuerySchema>;

// ── Logs ────────────────────────────────────────────────────────────────────

/** `ok` is 2xx, `error` is 5xx and upstream errors, `blocked` is 4xx (policy and limit blocks). */
export const consoleLogStatuses = ["ok", "error", "blocked"] as const;
export type ConsoleLogStatus = (typeof consoleLogStatuses)[number];

/** One request of the caller: metadata only, never the prompt or the response. */
export const consoleLogRowSchema = looseObject({
  id: z.string(),
  created_at: text,
  model: text,
  provider: text,
  endpoint: text,
  status_code: count,
  stream: flag,
  latency_ms: count,
  first_chunk_ms: count,
  input_tokens: count,
  output_tokens: count,
  cached_tokens: count,
  cost_krw: count,
  key_id: text,
  key_name: text,
  error_code: text,
  route_reason: text,
});
export type ConsoleLogRow = z.output<typeof consoleLogRowSchema>;

export const consoleLogsSchema = looseObject({
  rows: orDefault(z.array(consoleLogRowSchema), []),
  limit: orDefault(z.number(), 50),
  /** Empty on the last page; otherwise the `cursor` of the next one. */
  next_cursor: text,
  period: orDefault(looseObject({ from: text, to: text, timezone: orDefault(z.string(), "Asia/Seoul") }), {
    from: "",
    to: "",
    timezone: "Asia/Seoul",
  }),
});
export type ConsoleLogs = z.output<typeof consoleLogsSchema>;

const logFilter = {
  from: z.string().max(10).optional(),
  to: z.string().max(10).optional(),
  model: z.string().max(160).optional(),
  status: z.enum(consoleLogStatuses).optional(),
  key_id: z.string().max(128).optional(),
  /** Request ID prefix. */
  q: z.string().max(128).optional(),
};

export const consoleLogsQuerySchema = z
  .object({
    ...logFilter,
    limit: z.number().int().min(1).max(consoleLogsMaxLimit).optional(),
    cursor: z.string().max(512).optional(),
  })
  .strict();
export type ConsoleLogsQuery = z.input<typeof consoleLogsQuerySchema>;

/** The CSV export takes the filter of the list, without paging. */
export const consoleLogsExportQuerySchema = z.object(logFilter).strict();
export type ConsoleLogsExportQuery = z.input<typeof consoleLogsExportQuerySchema>;

// ── Spend limits ────────────────────────────────────────────────────────────

export const consoleQuotaSchema = looseObject({
  id: z.string(),
  /** `global`, `team`, `api_key` or `ip`. */
  scope: text,
  scope_label: text,
  /** `daily` or `monthly`. */
  period: text,
  limit_tokens: count,
  limit_krw: count,
  used_tokens: count,
  used_krw: count,
  /** The larger of the token and the amount ratio. */
  ratio: count,
  resets_at: text,
  enforced: orDefault(z.boolean(), true),
});
export type ConsoleQuota = z.output<typeof consoleQuotaSchema>;

export const consoleLimitKeySchema = looseObject({
  key_id: z.string(),
  name: text,
  prefix: text,
  budget_limit_krw: count,
  allowed_models: strings,
  denied_models: strings,
  expires_at: text,
});
export type ConsoleLimitKey = z.output<typeof consoleLimitKeySchema>;

export const consoleTeamBudgetSchema = looseObject({
  team: z.string(),
  monthly_krw: count,
  spent_krw: count,
  burn_ratio: count,
  projected_krw: count,
  exhaustion_date: text,
});
export type ConsoleTeamBudget = z.output<typeof consoleTeamBudgetSchema>;

export const consoleLimitsSchema = looseObject({
  timezone: orDefault(z.string(), "Asia/Seoul"),
  month: orDefault(
    looseObject({
      spent_krw: count,
      projected_krw: count,
      requests: count,
      day_of_month: count,
      days_in_month: count,
    }),
    { spent_krw: 0, projected_krw: 0, requests: 0, day_of_month: 0, days_in_month: 0 },
  ),
  /** Only the quotas that apply to the caller; empty means no limit is configured. */
  quotas: orDefault(z.array(consoleQuotaSchema), []),
  keys: orDefault(z.array(consoleLimitKeySchema), []),
  team_budgets: orDefault(z.array(consoleTeamBudgetSchema), []),
  blocked: orDefault(
    looseObject({
      last_30d: count,
      recent: orDefault(z.array(looseObject({ created_at: text, model: text, reason: text })), []),
    }),
    { last_30d: 0, recent: [] },
  ),
});
export type ConsoleLimits = z.output<typeof consoleLimitsSchema>;

// ── Rate limits ─────────────────────────────────────────────────────────────

/**
 * The caller's per-key limits per minute; 0 means unlimited and `enabled` is false when
 * both are 0. `*_source` says where they come from (`default`, `user`), and
 * `user_rpm`/`user_tpm` cap all of the caller's keys together (0 = no such cap).
 */
export const consoleRateLimitValuesSchema = looseObject({
  rpm: count,
  tpm: count,
  enabled: flag,
  rpm_source: orDefault(z.string(), "default"),
  tpm_source: orDefault(z.string(), "default"),
  user_rpm: count,
  user_tpm: count,
});
export type ConsoleRateLimitValues = z.output<typeof consoleRateLimitValuesSchema>;
const rateLimitValues = orDefault(consoleRateLimitValuesSchema, {
  rpm: 0,
  tpm: 0,
  enabled: false,
  rpm_source: "default",
  tpm_source: "default",
  user_rpm: 0,
  user_tpm: 0,
});

export const consoleRateHourSchema = looseObject({
  hour: z.string(),
  requests: count,
  tokens: count,
  peak_rpm: count,
  peak_tpm: count,
});
export type ConsoleRateHour = z.output<typeof consoleRateHourSchema>;

export const consoleRateLimitsSchema = looseObject({
  limits: rateLimitValues,
  request: orDefault(
    looseObject({ max_request_bytes: count, max_messages: count, max_output_tokens: count }),
    {
      max_request_bytes: 0,
      max_messages: 0,
      max_output_tokens: 0,
    },
  ),
  keys: orDefault(
    z.array(
      looseObject({
        key_id: z.string(),
        name: text,
        prefix: text,
        current_rpm: count,
        current_tpm: count,
        /** The key's own effective limits; `null` from a server that reports only `limits`. */
        rpm: nullableNumber,
        tpm: nullableNumber,
        rpm_source: text,
        tpm_source: text,
      }),
    ),
    [],
  ),
  /** The cap on all of the caller's keys together, when an administrator set one. */
  user_cap: orDefault(
    looseObject({ rpm: count, tpm: count, current_rpm: count, current_tpm: count }).nullable(),
    null,
  ),
  observed: orDefault(
    looseObject({
      window_hours: orDefault(z.number(), 24),
      peak_rpm: count,
      peak_tpm: count,
      peak_at: text,
      by_hour: orDefault(z.array(consoleRateHourSchema), []),
    }),
    { window_hours: 24, peak_rpm: 0, peak_tpm: 0, peak_at: "", by_hour: [] },
  ),
  throttled: orDefault(looseObject({ last_24h: count, last_7d: count }), { last_24h: 0, last_7d: 0 }),
});
export type ConsoleRateLimits = z.output<typeof consoleRateLimitsSchema>;

// ── Capacity ────────────────────────────────────────────────────────────────

export const consoleCapacityModelSchema = looseObject({
  model: z.string(),
  provider: text,
  /** `healthy`, `degraded`, `down` or `unknown`. */
  status: orDefault(z.string(), "unknown"),
  requests: count,
  error_rate: count,
  p50_latency_ms: count,
  p95_latency_ms: count,
  p50_first_chunk_ms: count,
  output_tokens_per_sec: nullableNumber,
});
export type ConsoleCapacityModel = z.output<typeof consoleCapacityModelSchema>;

export const consoleCapacityHourSchema = looseObject({
  hour: z.string(),
  requests: count,
  tokens: count,
  errors: count,
  peak_rpm: count,
  peak_tpm: count,
});
export type ConsoleCapacityHour = z.output<typeof consoleCapacityHourSchema>;

export const consoleCapacitySchema = looseObject({
  window_hours: orDefault(z.number(), 24),
  /** Only the models the caller used in the window. */
  models: orDefault(z.array(consoleCapacityModelSchema), []),
  by_hour: orDefault(z.array(consoleCapacityHourSchema), []),
  limits: rateLimitValues,
  /** Observed peak over the limit; `null` while the limit is off. */
  headroom: orDefault(looseObject({ rpm_ratio: nullableNumber, tpm_ratio: nullableNumber }), {
    rpm_ratio: null,
    tpm_ratio: null,
  }),
});
export type ConsoleCapacity = z.output<typeof consoleCapacitySchema>;

export const consoleCapacityQuerySchema = z
  .object({ hours: z.number().int().min(1).max(consoleMaxCapacityHours).optional() })
  .strict();
export type ConsoleCapacityQuery = z.input<typeof consoleCapacityQuerySchema>;

// ── Endpoints ───────────────────────────────────────────────────────────────

export const consoleUsageEndpoints = {
  usage: operation<WithQuery<GetMeUsageData, ConsoleUsageQuery>, GetMeUsageResponse>()(
    "GET",
    "/me/usage",
    consoleUsageSchema,
    consoleUsageQuerySchema,
  ),
  /** The CSV of the same filter is `fileEndpoints.consoleLogs`. */
  logs: operation<WithQuery<GetMeLogsData, ConsoleLogsQuery>, GetMeLogsResponse>()(
    "GET",
    "/me/logs",
    consoleLogsSchema,
    consoleLogsQuerySchema,
  ),
  limits: operation<GetMeLimitsData, GetMeLimitsResponse>()("GET", "/me/limits", consoleLimitsSchema),
  rateLimits: operation<GetMeRateLimitsData, GetMeRateLimitsResponse>()(
    "GET",
    "/me/rate-limits",
    consoleRateLimitsSchema,
  ),
  capacity: operation<WithQuery<GetMeCapacityData, ConsoleCapacityQuery>, GetMeCapacityResponse>()(
    "GET",
    "/me/capacity",
    consoleCapacitySchema,
    consoleCapacityQuerySchema,
  ),
} as const;
