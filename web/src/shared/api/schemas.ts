import { z } from "zod";

import { isValidIPAddress } from "@/shared/utils/ip-address";

import { fitsUTF8Bytes } from "@/shared/utils/utf8";

import type {
  AdminModel as GeneratedAdminModel,
  AdminModelDeprecation as GeneratedAdminModelDeprecation,
  AdminModelPartialFailure as GeneratedAdminModelPartialFailure,
  AdminModelProvider as GeneratedAdminModelProvider,
  AdminModelsResponse as GeneratedAdminModelsResponse,
  AdminStatsResponse as GeneratedAdminStatsResponse,
  AppRequestSummary as GeneratedAppRequestSummary,
  AppRequestsResponse as GeneratedAppRequestsResponse,
  AuthMeResponse as GeneratedAuthMeResponse,
  AuthTokenResponse as GeneratedAuthTokenResponse,
  AuthUser as GeneratedAuthUser,
  GetReadyErrors as GeneratedReadyErrors,
  HealthResponse as GeneratedHealthResponse,
  KeycloakLogoutResponse as GeneratedKeycloakLogoutResponse,
  MigrationFeature as GeneratedMigrationFeature,
  ModelPrice as GeneratedModelPrice,
  ModelPricingVersion as GeneratedModelPricingVersion,
  ModelQualityResponse as GeneratedModelQualityResponse,
  ModelQualityScore as GeneratedModelQualityScore,
  ModelUsageTag as GeneratedModelUsageTag,
  ModelUsageTagsResponse as GeneratedModelUsageTagsResponse,
  OpsRiskResponse as GeneratedOpsRiskResponse,
  OpsStatus as GeneratedOpsStatus,
  PricingResponse as GeneratedPricingResponse,
  ReadyResponse as GeneratedReadyResponse,
  RoutingHealthResponse as GeneratedRoutingHealthResponse,
  SsoStatusResponse as GeneratedSsoStatusResponse,
  UiBootstrapResponse as GeneratedUiBootstrapResponse,
} from "@/shared/api/generated";
import { appRequestRefPattern } from "@/shared/api/app-request-ref";
import { providerRefPattern } from "@/shared/api/provider-ref";

export const authUserSchema = z.object({
  id: z.string(),
  email: z.string().default(""),
  name: z.string().optional(),
  role: z.string(),
  roles: z.array(z.string()).default([]),
  team_id: z.string().default(""),
  cost_center: z.string().optional(),
  scopes: z.array(z.string()).default([]),
  features: z.record(z.string(), z.boolean()).default({}),
  default_home: z.string().optional(),
}) satisfies z.ZodType<GeneratedAuthUser>;

export const tokenUserSchema = authUserSchema;

export const tokenPairSchema = z.object({
  access_token: z.string().min(1),
  refresh_token: z.string().min(1),
  token_type: z.literal("Bearer"),
  expires_in: z.number(),
  refresh_expires_in: z.number(),
  user: tokenUserSchema.optional(),
}) satisfies z.ZodType<GeneratedAuthTokenResponse>;

export const authMeSchema = z.object({
  auth_enabled: z.boolean(),
  credential_prefixes: z.array(utf8BoundedString(512)).max(64).optional(),
  version: z.string(),
  expires_at: z.number().optional(),
  menu_version: z.number().optional(),
  user: authUserSchema.optional(),
}) satisfies z.ZodType<GeneratedAuthMeResponse>;

export const ssoStatusSchema = z.object({
  keycloak_enabled: z.boolean(),
  allow_local_login: z.boolean(),
  login_url: z.string(),
  // Optional so an older gateway without silent SSO still bootstraps; absent means off.
  auto_login: z.boolean().optional(),
}) satisfies z.ZodType<GeneratedSsoStatusResponse>;

export const logoutResponseSchema = z.object({
  status: z.literal("logged_out"),
  end_session_url: z.string(),
}) satisfies z.ZodType<GeneratedKeycloakLogoutResponse>;

export const gatewayHealthSchema = z.object({
  status: z.literal("ok"),
}) satisfies z.ZodType<GeneratedHealthResponse>;

export const readinessSchema = z.object({
  status: z.literal("ready"),
}) satisfies z.ZodType<GeneratedReadyResponse>;

export const readinessFailureSchema = z.object({
  status: z.literal("not_ready"),
  error: z.string().min(1),
}) satisfies z.ZodType<GeneratedReadyErrors[503]>;

export const openAIErrorSchema = z.object({
  error: z.object({
    message: z.string(),
    type: z.string().optional(),
    param: z.unknown().nullable().optional(),
    code: z.string().nullable().optional(),
  }),
  request_id: z.string().optional(),
});

export const navigationSchema = z.object({
  allowed_tabs: z.array(z.string()),
  default_home: z.string(),
  role: z.string(),
  scopes: z.array(z.string()),
  features: z.record(z.string(), z.boolean()),
  menu_version: z.number(),
  menus: z.array(z.record(z.string(), z.unknown())),
});

export const migrationStatusSchema = z.enum([
  "hidden",
  "legacy",
  "preview_read_only",
  "preview",
  "stable",
  "deprecated",
  "retired",
]);

export const migrationFeatureSchema = z.object({
  feature_id: z.string(),
  title: z.string(),
  app_path: z.string().refine((value) => value === "/app" || value.startsWith("/app/")),
  legacy_path: z.string().startsWith("/admin"),
  status: migrationStatusSchema,
  risk_level: z.enum(["low", "medium", "high", "critical"]),
  required_permission: z.string(),
  read_only: z.boolean(),
  enabled_roles: z.array(z.string()),
  rollout_percent: z.number().int().min(0).max(100),
  fallback_enabled: z.boolean(),
  minimum_api_version: z.string(),
  available: z.boolean(),
  availability_reason: z.string().optional(),
}) satisfies z.ZodType<GeneratedMigrationFeature>;

export const uiBootstrapSchema = z.object({
  backend_version: z.string(),
  ui_version: z.string(),
  api_version: z.string(),
  ui: z.object({
    enabled: z.boolean(),
    default_entry: z.string(),
    legacy_fallback: z.boolean(),
    feedback_enabled: z.boolean(),
    telemetry_enabled: z.boolean(),
  }),
  authentication: z.object({
    enabled: z.boolean(),
    authenticated: z.boolean(),
    mode: z.enum(["open", "session", "legacy_token"]),
    keycloak_enabled: z.boolean(),
    allow_local_login: z.boolean(),
    auto_login: z.boolean().optional(),
    sso_login_url: z.string(),
    credential_prefixes: z.array(utf8BoundedString(512)).max(64).optional(),
  }),
  user: authUserSchema.nullable().optional(),
  roles: z.array(z.string()),
  // Server role decisions and optional Legacy navigation support. Missing support stays off.
  capabilities: z
    .object({
      raw_prompt_view: z.boolean(),
      legacy_request_detail: z.boolean().optional(),
      legacy_request_direct_detail: z.boolean().optional(),
      legacy_provider_detail: z.boolean().optional(),
      legacy_prompt_library: z.boolean().optional(),
      legacy_model_detail: z.boolean().optional(),
      legacy_text2sql_schema_detail: z.boolean().optional(),
      legacy_work_app_detail: z.boolean().optional(),
      legacy_workflow_detail: z.boolean().optional(),
      legacy_skill_detail: z.boolean().optional(),
      legacy_skill_reference_detail: z.boolean().optional(),
      legacy_session_detail: z.boolean().optional(),
      legacy_access_detail: z.boolean().optional(),
      legacy_routing_rule_detail: z.boolean().optional(),
      legacy_policy_detail: z.boolean().optional(),
      legacy_request_filters: z.boolean().optional(),
    })
    .default({ raw_prompt_view: false }),
  permissions: z.array(z.string()),
  allowed_features: z.array(z.string()),
  migration_registry: z.array(migrationFeatureSchema),
  system_status: z.object({ status: z.enum(["healthy", "degraded"]) }),
  legacy_route_map: z.record(z.string(), z.string()),
  // Sent only when an administrator asks for `view_as_role` (v0.86.188 and later).
  preview: z
    .object({
      role: z.string(),
      role_label: z.string(),
      scopes: z.array(z.string()),
      allowed_features: z.array(z.string()),
      migration_registry: z.array(migrationFeatureSchema),
      default_entry: z.string(),
      roles: z.array(z.object({ id: z.string(), label: z.string() })),
    })
    .optional(),
}) satisfies z.ZodType<GeneratedUiBootstrapResponse>;

const countSchema = z.number().int().nonnegative();
const measurementSchema = z.number().nonnegative();
const percentageSchema = z.number().min(0).max(100);
const timestampSchema = z.string().datetime({ offset: true });

function utf8BoundedString(maxBytes: number): z.ZodString {
  return z.string().refine((value) => fitsUTF8Bytes(value, maxBytes), {
    message: `UTF-8 ${maxBytes}바이트 이하여야 합니다.`,
  });
}

const appRequestTimestampSchema = timestampSchema.refine((value) => fitsUTF8Bytes(value, 30), {
  message: "요청 시각은 UTF-8 30바이트 이하여야 합니다.",
});

const appRequestSafeIntegerSchema = z.number().int().min(0).max(Number.MAX_SAFE_INTEGER);
const appRequestCountSchema = z.number().int().min(0).max(2_147_483_647);
const appRequestCostSchema = z.number().min(0).max(1_000_000_000_000_000);
export const providerRefSchema = z.string().regex(providerRefPattern);

export const latencyQuantilesSchema = z.object({
  p50: countSchema,
  p95: countSchema,
  p99: countSchema,
});

export const groupedStatSchema = z.object({
  key: z.string(),
  requests: countSchema,
  tokens: countSchema,
  cost_krw: measurementSchema,
  average_latency_ms: measurementSchema,
});

export const languageStatSchema = z.object({
  language: z.string(),
  requests: countSchema,
  average_confidence: z.number().min(0).max(1),
});

export const requestStatusStatSchema = z.object({
  class: z.enum(["2xx", "3xx", "4xx", "quota", "5xx"]),
  requests: countSchema,
});

export const userSummarySchema = z.object({
  api_key_id: z.string(),
  name: z.string(),
  owner: z.string(),
  team: z.string(),
  status: z.string(),
  requests: countSchema,
  tokens: countSchema,
  cost_krw: measurementSchema,
  average_latency_ms: measurementSchema,
  last_seen: z.string(),
});

export const embeddingCacheStatsSchema = z.object({
  entries: countSchema,
  bytes: countSchema,
  total_hits: countSchema,
  top_models: z.array(
    z.object({
      model: z.string(),
      entries: countSchema,
      hits: countSchema,
    }),
  ),
});

/** GET /admin/timeseries — request, token and cost totals per day or hour bucket. */
export const adminTimeseriesSchema = z.object({
  bucket: z.string(),
  since: z.string(),
  points: z.array(
    z.object({
      date: z.string(),
      bucket: z.string(),
      requests: countSchema,
      tokens: countSchema,
      cost_krw: measurementSchema,
    }),
  ),
});

/** GET /admin/heatmap — request counts by KST weekday (0=Sunday) and hour. */
export const adminHeatmapSchema = z.object({
  since: z.string(),
  cells: z.array(z.object({ day: z.number().int(), hour: z.number().int(), requests: countSchema })),
});

export const adminStatsSchema = z.object({
  total_requests: countSchema,
  total_tokens: countSchema,
  total_cost_krw: measurementSchema,
  average_latency_ms: measurementSchema,
  by_ip: z.array(groupedStatSchema),
  by_model: z.array(groupedStatSchema),
  by_language: z.array(languageStatSchema),
  by_status: z.array(requestStatusStatSchema),
  top_users: z.array(userSummarySchema),
  latency_quantiles: latencyQuantilesSchema,
  first_chunk_quantiles: latencyQuantilesSchema,
  cache: embeddingCacheStatsSchema,
  failover_total: countSchema,
  cache_hits: countSchema,
  cache_misses: countSchema,
}) satisfies z.ZodType<GeneratedAdminStatsResponse>;

export const providerHealthScoreSchema = z.object({
  provider: z.string(),
  provider_ref: providerRefSchema,
  score: z.number().int().min(0).max(100),
  requests: countSchema,
  average_latency_ms: measurementSchema,
  p95_latency_ms: countSchema,
  timeouts: countSchema,
  rate_429: countSchema,
  rate_5xx: countSchema,
  fallbacks: countSchema,
  fallback_rate: z.number().min(0).max(1),
});

export const opsStatusSchema = z.object({
  generated_at: timestampSchema,
  providers: z.array(providerHealthScoreSchema),
  logging: z.object({
    queue_depth: countSchema,
    written: countSchema,
    dropped: countSchema,
  }),
  fallback: z.object({
    path: z.string(),
    exists: z.boolean(),
    lines: countSchema,
    bytes: countSchema,
    modified_at: z.union([z.literal(""), timestampSchema]),
  }),
  security: z.object({
    auth_enabled: z.boolean(),
    dev_secret: z.boolean(),
    raw_prompts_logged: z.boolean(),
    raw_bodies_logged: z.boolean(),
    pricing_configured: z.boolean(),
  }),
  disk: z.object({
    path: z.string(),
    available: z.boolean(),
    free_bytes: countSchema,
    total_bytes: countSchema,
    used_percent: percentageSchema,
  }),
  partial_failures: z
    .array(
      z.object({
        component: z.enum(["providers", "fallback"]),
        code: z.enum(["provider_health_unavailable", "fallback_stats_unavailable"]),
        message: z.string().min(1),
      }),
    )
    .optional(),
}) satisfies z.ZodType<GeneratedOpsStatus>;

export const opsRiskSchema = z.object({
  score: z.number().int().min(0).max(100),
  tier: z.enum(["low", "medium", "high", "critical"]),
  factors: z.array(
    z.object({
      key: z.string(),
      points: z.number().int().min(0).max(100),
      severity: z.enum(["info", "warning", "critical"]),
      message: z.string(),
    }),
  ),
});

export const opsRiskResponseSchema = z.object({
  risk: opsRiskSchema,
  status: opsStatusSchema,
}) satisfies z.ZodType<GeneratedOpsRiskResponse>;

const goDurationSchema = z
  .string()
  .trim()
  .regex(/^(?:\d+(?:\.\d+)?(?:ns|us|µs|ms|s|m|h))+$/i);

export const routingHealthQuerySchema = z
  .object({
    window: z.union([z.enum(["1h", "6h", "24h", "1d", "7d", "30d"]), goDurationSchema]).optional(),
    threshold: z.number().int().min(0).max(100).optional(),
  })
  .strict();

export const routingHealthSchema = z.object({
  since: timestampSchema,
  until: timestampSchema,
  threshold: z.number().int().min(0).max(100),
  providers: z.array(providerHealthScoreSchema),
  ranking: z.array(
    z.object({
      rank: z.number().int().positive(),
      provider: z.string(),
      provider_ref: providerRefSchema,
      score: z.number().int().min(0).max(100),
      requests: countSchema,
      fallback_rate: z.number().min(0).max(1),
      p95_latency_ms: countSchema,
      average_latency_ms: measurementSchema,
    }),
  ),
  degraded: z.array(providerHealthScoreSchema),
  alerts: z.array(
    z.object({
      provider: z.string(),
      provider_ref: providerRefSchema,
      code: z.string(),
      severity: z.enum(["info", "warning", "critical"]),
      message: z.string(),
    }),
  ),
  trend: z.array(
    z.object({
      since: timestampSchema,
      until: timestampSchema,
      providers: z.array(providerHealthScoreSchema),
    }),
  ),
  breakers: z.object({
    enabled: z.boolean(),
    threshold: z.number().int().positive(),
    cooldown_seconds: countSchema,
    states: z.array(
      z.object({
        provider: z.string(),
        provider_ref: providerRefSchema,
        phase: z.enum(["closed", "open", "half_open"]),
        failures: countSchema,
        opens: countSchema,
        last_reason: z.string().optional(),
        last_failure_at: timestampSchema.optional(),
        opened_at: timestampSchema.optional(),
        retry_in_seconds: countSchema.optional(),
      }),
    ),
    shared: z.boolean(),
    instance_id: z.string(),
  }),
}) satisfies z.ZodType<GeneratedRoutingHealthResponse>;

export const providerSchema = z.object({
  name: z.string().min(1),
  provider_ref: providerRefSchema,
  base_url: z.string().min(1),
  api_key_configured: z.boolean(),
  timeout_ms: countSchema,
  enabled: z.boolean(),
  model_patterns: z.string(),
  failover_group: z.string(),
  priority: z.number().int().positive(),
  created_at: z.string().min(1),
});

export const providerListSchema = z.object({
  providers: z.array(providerSchema),
});

export const providerSLOMetricSchema = z.object({
  target: z.number().nonnegative(),
  actual: z.number().nonnegative(),
  breached: z.boolean(),
  enforced: z.boolean(),
});

export const providerSLOSchema = z.object({
  provider: z.string().min(1),
  provider_ref: providerRefSchema,
  availability_target: z.number().nonnegative(),
  p95_latency_target_ms: countSchema,
  error_rate_target: z.number().nonnegative(),
  fallback_rate_target: z.number().nonnegative(),
  enabled: z.boolean(),
  note: z.string(),
  updated_at: z.string().min(1),
});

export const providerSLOEvaluationSchema = z.object({
  provider: z.string().min(1),
  provider_ref: providerRefSchema,
  requests: countSchema,
  enabled: z.boolean(),
  breached: z.boolean(),
  metrics: z.object({
    availability: providerSLOMetricSchema,
    p95_latency_ms: providerSLOMetricSchema,
    error_rate: providerSLOMetricSchema,
    fallback_rate: providerSLOMetricSchema,
  }),
});

export const providerSLOResponseSchema = z.object({
  slos: z.array(providerSLOSchema),
  evaluations: z.array(providerSLOEvaluationSchema),
  since: timestampSchema,
});

export const providerSLOQuerySchema = z
  .object({
    window: z.union([z.enum(["1h", "6h", "24h", "1d", "7d", "30d"]), goDurationSchema]).optional(),
  })
  .strict();

export const adminModelDeprecationSchema = z
  .object({
    action: z.enum(["warn", "rewrite", "block"]),
    id: z.string(),
    message: z.string(),
    model_glob: z.string(),
    replacement: z.string(),
    retired: z.boolean(),
    sunset_date: z.string(),
    sunset_reached: z.boolean(),
  })
  .strict() satisfies z.ZodType<GeneratedAdminModelDeprecation>;

export const adminModelSchema = z
  .object({
    created: z.number().int().nonnegative().nullable(),
    deprecation: adminModelDeprecationSchema.nullable(),
    fetched_at: timestampSchema,
    id: z.string().min(1),
    object: z.string(),
    owned_by: z.string(),
    provider: z.string().min(1),
    provider_ref: providerRefSchema,
    source: z.enum(["live", "cache", "agent_route"]),
    stale: z.boolean(),
    virtual: z.boolean(),
    shadowed: z.boolean(),
    shadowed_by: z.string(),
  })
  .strict() satisfies z.ZodType<GeneratedAdminModel>;

export const adminModelProviderSchema = z
  .object({
    fetched_at: timestampSchema.optional(),
    model_count: countSchema,
    provider: z.string().min(1),
    provider_ref: providerRefSchema,
    source: z.enum(["live", "cache", "agent_route"]),
    stale: z.boolean(),
    status: z.enum(["ok", "failed", "skipped"]),
  })
  .strict() satisfies z.ZodType<GeneratedAdminModelProvider>;

export const adminModelPartialFailureSchema = z
  .object({
    code: z.string().min(1),
    message: z.string().min(1),
    provider: z.string().min(1),
    provider_ref: providerRefSchema,
  })
  .strict() satisfies z.ZodType<GeneratedAdminModelPartialFailure>;

export const adminModelsResponseSchema = z
  .object({
    generated_at: timestampSchema,
    models: z.array(adminModelSchema),
    partial_failures: z.array(adminModelPartialFailureSchema),
    providers: z.array(adminModelProviderSchema),
    request_id: z.string(),
  })
  .strict() satisfies z.ZodType<GeneratedAdminModelsResponse>;

const categoryScoreSchema = z
  .object({
    pass_rate: z.number().min(0).max(1),
    samples: countSchema,
  })
  .strict();

export const modelQualityScoreSchema = z
  .object({
    categories: z.record(z.string(), categoryScoreSchema),
    eval_pass_rate: z.number().min(0).max(1),
    eval_samples: countSchema,
    golden_pass_rate: z.number().min(0).max(1),
    golden_samples: countSchema,
    model: z.string().min(1),
    quality_score: z.number().min(0).max(100),
    requests: countSchema,
    success_rate: z.number().min(0).max(1),
  })
  .strict() satisfies z.ZodType<GeneratedModelQualityScore>;

export const modelQualityResponseSchema = z
  .object({
    categories: z.array(z.string()),
    models: z.array(modelQualityScoreSchema),
    since: timestampSchema,
  })
  .strict() satisfies z.ZodType<GeneratedModelQualityResponse>;

export const modelPriceSchema = z
  .object({
    cached_input_krw_per_1m: z.number(),
    input_krw_per_1m: z.number(),
    output_krw_per_1m: z.number(),
  })
  .strict() satisfies z.ZodType<GeneratedModelPrice>;

export const modelPricingVersionSchema = z
  .object({
    cached_input_krw_per_1m: z.number(),
    created_at: timestampSchema,
    id: z.string(),
    input_krw_per_1m: z.number(),
    model: z.string(),
    note: z.string(),
    output_krw_per_1m: z.number(),
    source: z.string(),
  })
  .strict() satisfies z.ZodType<GeneratedModelPricingVersion>;

export const pricingResponseSchema = z
  .object({
    effective: z.record(z.string(), modelPriceSchema),
    versions: z.array(modelPricingVersionSchema),
  })
  .strict() satisfies z.ZodType<GeneratedPricingResponse>;

export const modelUsageTagSchema = z
  .object({
    avoid_for: z.string(),
    good_for: z.string(),
    model: z.string().min(1),
    risk_note: z.string(),
    updated_at: timestampSchema,
    updated_by: z.string(),
  })
  .strict() satisfies z.ZodType<GeneratedModelUsageTag>;

export const modelUsageTagsResponseSchema = z
  .object({ tags: z.array(modelUsageTagSchema) })
  .strict() satisfies z.ZodType<GeneratedModelUsageTagsResponse>;

const appRequestSummaryV1Shape = {
  request_id: utf8BoundedString(512).min(1),
  trace_id: utf8BoundedString(512),
  session_id: utf8BoundedString(512),
  api_key_id: utf8BoundedString(512),
  ip: utf8BoundedString(128),
  method: utf8BoundedString(32),
  model: utf8BoundedString(256),
  provider_ref: z.string().regex(providerRefPattern),
  provider_display: utf8BoundedString(256),
  endpoint: utf8BoundedString(512),
  stream: z.boolean(),
  status_code: z.number().int().min(0).max(999),
  latency_ms: appRequestSafeIntegerSchema,
  first_chunk_ms: appRequestSafeIntegerSchema,
  prompt_tokens: appRequestCountSchema,
  completion_tokens: appRequestCountSchema,
  total_tokens: appRequestCountSchema,
  cached_tokens: appRequestCountSchema,
  reasoning_tokens: appRequestCountSchema,
  estimated_cost: appRequestCostSchema,
  currency: utf8BoundedString(16),
  finish_reason: utf8BoundedString(256),
  created_at: appRequestTimestampSchema,
} as const;

const appRequestSummaryV1Schema = z.object(appRequestSummaryV1Shape).strict();

export const appRequestSummarySchema = z
  .object({
    ...appRequestSummaryV1Shape,
    request_ref: z.string().regex(appRequestRefPattern),
    request_filterable: z.boolean(),
    trace_filterable: z.boolean(),
  })
  .strict() satisfies z.ZodType<GeneratedAppRequestSummary>;

const appRequestsEnvelopeShape = {
  limit: z.number().int().min(1).max(200),
  next_cursor: utf8BoundedString(4096).min(1).optional(),
  previous_cursor: utf8BoundedString(4096).min(1).optional(),
  generated_at: appRequestTimestampSchema,
} as const;

const appRequestsV2ResponseSchema = z
  .object({ requests: z.array(appRequestSummarySchema).max(200), ...appRequestsEnvelopeShape })
  .strict() satisfies z.ZodType<GeneratedAppRequestsResponse>;

const appRequestsV1ResponseSchema = z
  .object({ requests: z.array(appRequestSummaryV1Schema).max(200), ...appRequestsEnvelopeShape })
  .strict();

const legacyRequestRefSuffix = "0".repeat(21);

function legacyRequestRef(index: number): string {
  const ordinal = index.toString(36).padStart(22, "0");
  return `req_${ordinal}.${legacyRequestRefSuffix}`;
}

// During a non-sticky rolling deployment, a v0.83 UI request can reach a v0.82
// pod after bootstrap. Decode that already-safe projection conservatively: the
// list remains usable, while identity-dependent filters and trace handoff stay
// disabled until a v2 response arrives.
export const appRequestsResponseSchema = z.union([
  appRequestsV2ResponseSchema.transform((response) => ({
    ...response,
    request_contract_version: 2 as const,
  })),
  appRequestsV1ResponseSchema.transform((response) => ({
    ...response,
    request_contract_version: 1 as const,
    requests: response.requests.map((request, index) => ({
      ...request,
      request_ref: legacyRequestRef(index),
      request_filterable: false,
      trace_filterable: false,
    })),
  })),
]);

export const appRequestsQuerySchema = z
  .object({
    exclude_models: z.boolean().optional(),
    limit: z.number().int().min(1).max(200).optional(),
    from: utf8BoundedString(64).optional(),
    to: utf8BoundedString(64).optional(),
    tz: utf8BoundedString(64).optional(),
    status: z
      .union([z.enum(["success", "error", "4xx", "5xx"]), z.string().regex(/^[1-5][0-9]{2}$/)])
      .optional(),
    model: utf8BoundedString(256).optional(),
    provider_ref: z.string().regex(providerRefPattern).optional(),
    request_id: utf8BoundedString(512).optional(),
    trace_id: utf8BoundedString(512).optional(),
    session_id: utf8BoundedString(512).optional(),
    api_key_id: utf8BoundedString(512).optional(),
    ip: utf8BoundedString(128).refine(isValidIPAddress, "올바른 IP 주소를 입력하세요.").optional(),
    language: utf8BoundedString(64).optional(),
    cursor: utf8BoundedString(4096).optional(),
  })
  .strict();

export const adminModelsQuerySchema = z
  .object({ provider: z.string().min(1).optional(), model: z.string().min(1).optional() })
  .strict();

/** The dashboard chart windows the server accepts, plus its bucket sizes. */
export const timeseriesQuerySchema = z
  .object({
    window: z.enum(["1h", "24h", "7d", "30d"]),
    bucket: z.enum(["hour", "day"]),
  })
  .strict();

export const heatmapQuerySchema = z.object({ window: z.enum(["7d", "30d"]) }).strict();

export const modelQualityQuerySchema = z
  .object({
    window: z.union([z.enum(["1h", "6h", "24h", "1d", "7d", "30d"]), goDurationSchema]).optional(),
  })
  .strict();

export const pricingQuerySchema = z
  .object({
    model: z.string().min(1).optional(),
    limit: z.number().int().positive().optional(),
  })
  .strict();

export type AuthMe = z.output<typeof authMeSchema>;
export type AuthUser = z.output<typeof authUserSchema>;
export type AdminStats = z.output<typeof adminStatsSchema>;
export type AdminTimeseries = z.output<typeof adminTimeseriesSchema>;
export type AdminHeatmap = z.output<typeof adminHeatmapSchema>;
export type AdminModel = z.output<typeof adminModelSchema>;
export type AdminModelsResponse = z.output<typeof adminModelsResponseSchema>;
export type AdminModelsQuery = z.input<typeof adminModelsQuerySchema>;
export type AppRequestSummary = z.output<typeof appRequestSummarySchema>;
export type AppRequestsQuery = z.input<typeof appRequestsQuerySchema>;
export type AppRequestsResponse = z.output<typeof appRequestsResponseSchema>;
export type AdminModelPartialFailure = z.output<typeof adminModelPartialFailureSchema>;
export type GatewayHealth = z.output<typeof gatewayHealthSchema>;
export type OpsRisk = z.output<typeof opsRiskSchema>;
export type OpsRiskResponse = z.output<typeof opsRiskResponseSchema>;
export type OpsStatus = z.output<typeof opsStatusSchema>;
export type Provider = z.output<typeof providerSchema>;
export type ProviderList = z.output<typeof providerListSchema>;
export type ProviderSLO = z.output<typeof providerSLOSchema>;
export type ProviderSLOEvaluation = z.output<typeof providerSLOEvaluationSchema>;
export type ProviderSLOQuery = z.input<typeof providerSLOQuerySchema>;
export type ProviderSLOResponse = z.output<typeof providerSLOResponseSchema>;
export type ModelPrice = z.output<typeof modelPriceSchema>;
export type ModelQualityResponse = z.output<typeof modelQualityResponseSchema>;
export type ModelQualityQuery = z.input<typeof modelQualityQuerySchema>;
export type TimeseriesQuery = z.input<typeof timeseriesQuerySchema>;
export type ModelQualityScore = z.output<typeof modelQualityScoreSchema>;
export type ModelUsageTag = z.output<typeof modelUsageTagSchema>;
export type ModelUsageTagsResponse = z.output<typeof modelUsageTagsResponseSchema>;
export type PricingQuery = z.input<typeof pricingQuerySchema>;
export type PricingResponse = z.output<typeof pricingResponseSchema>;
export type Readiness = z.output<typeof readinessSchema>;
export type ReadinessFailure = z.output<typeof readinessFailureSchema>;
export type RoutingHealth = z.output<typeof routingHealthSchema>;
export type RoutingHealthQuery = z.input<typeof routingHealthQuerySchema>;
export type SsoStatus = z.output<typeof ssoStatusSchema>;
export type TokenPair = z.output<typeof tokenPairSchema>;
export type UIBootstrap = z.output<typeof uiBootstrapSchema>;
export type UICapabilities = UIBootstrap["capabilities"];
export type UIViewPreview = NonNullable<UIBootstrap["preview"]>;

/** `view_as_role` asks an administrator's bootstrap for a role preview (docs/USER_CONSOLE_DESIGN.md §6). */
export const uiBootstrapQuerySchema = z
  .object({
    view_as_role: z
      .string()
      .regex(/^[a-z0-9_.-]{1,64}$/u)
      .optional(),
  })
  .strict();
export type UIBootstrapFeature = z.output<typeof migrationFeatureSchema>;
