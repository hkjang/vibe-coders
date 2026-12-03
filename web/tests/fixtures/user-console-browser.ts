import { expect, type Page } from "@playwright/test";
import type { UiBootstrapResponse } from "../../src/shared/api/generated";

// A developer without admin:read on a server that offers the user console
// (docs/USER_CONSOLE_DESIGN.md). Every response is synthetic.

export const consoleVersion = "v0.86.187";

const consoleFeatures: ReadonlyArray<readonly [id: string, title: string, path: string]> = [
  ["my.dashboard", "대시보드", "/app/console"],
  ["my.playground", "플레이그라운드", "/app/console/playground"],
  ["my.keys", "API 키", "/app/console/keys"],
  ["my.usage", "사용량", "/app/console/usage"],
  ["my.cost", "비용", "/app/console/cost"],
  ["my.capacity", "용량", "/app/console/capacity"],
  ["my.logs", "로그", "/app/console/logs"],
  ["my.spend_limits", "지출 한도", "/app/console/limits"],
  ["my.rate_limits", "속도 제한", "/app/console/rate-limits"],
  ["my.notices", "공지", "/app/console/notices"],
  ["my.feedback", "피드백", "/app/console/feedback"],
  ["my.contact", "문의하기", "/app/console/contact"],
  ["my.docs", "문서", "/app/console/docs"],
];

const days = Array.from({ length: 30 }, (_, index) => {
  const date = new Date(Date.UTC(2030, 0, 1 + index));
  return date.toISOString().slice(0, 10);
});
const hours = Array.from(
  { length: 24 },
  (_, index) => `2030-01-30T${String(index).padStart(2, "0")}:00:00+09:00`,
);

export const consoleUsage = {
  period: {
    from: days[0],
    to: days[29],
    days: 30,
    timezone: "Asia/Seoul",
    prev_from: "2029-12-02",
    prev_to: "2029-12-31",
  },
  has_keys: true,
  totals: {
    requests: 47_912,
    errors: 120,
    input_tokens: 8_400_000,
    output_tokens: 2_100_000,
    cached_tokens: 3_360_000,
    reasoning_tokens: 12_000,
    total_tokens: 10_500_000,
    cost_krw: 184_300,
    cache_hit_rate: 0.4,
    avg_latency_ms: 820,
  },
  previous: {
    requests: 40_000,
    errors: 90,
    input_tokens: 7_000_000,
    output_tokens: 2_000_000,
    cached_tokens: 2_000_000,
    reasoning_tokens: 0,
    total_tokens: 9_000_000,
    cost_krw: 150_000,
    cache_hit_rate: 0.29,
    avg_latency_ms: 900,
  },
  by_day: days.map((day, index) => ({
    day,
    requests: 1_200 + ((index * 37) % 600),
    errors: index % 5,
    input_tokens: 220_000 + ((index * 53) % 9) * 14_000,
    output_tokens: 60_000 + ((index * 31) % 7) * 5_000,
    cached_tokens: 90_000 + ((index * 17) % 5) * 9_000,
    cost_krw: 5_200 + ((index * 29) % 8) * 450,
  })),
  by_model: [
    {
      model: "public-large",
      provider: "공개 공급자",
      requests: 30_000,
      errors: 80,
      input_tokens: 6_000_000,
      output_tokens: 1_500_000,
      cached_tokens: 2_400_000,
      total_tokens: 7_500_000,
      cost_krw: 150_000,
      avg_latency_ms: 950,
      first_used_at: "2029-10-01T03:00:00Z",
      last_used_at: "2030-01-30T01:00:00Z",
      price: { input_krw_per_1m: 4_000, output_krw_per_1m: 20_000, cached_input_krw_per_1m: 400 },
    },
    {
      model: "public-small",
      provider: "공개 공급자",
      requests: 17_000,
      errors: 40,
      input_tokens: 2_300_000,
      output_tokens: 580_000,
      cached_tokens: 900_000,
      total_tokens: 2_880_000,
      cost_krw: 34_300,
      avg_latency_ms: 410,
      first_used_at: "2029-11-12T03:00:00Z",
      last_used_at: "2030-01-30T02:00:00Z",
      price: { input_krw_per_1m: 300, output_krw_per_1m: 1_500, cached_input_krw_per_1m: 30 },
    },
    {
      model: "public-local",
      provider: "",
      requests: 912,
      errors: 0,
      input_tokens: 100_000,
      output_tokens: 20_000,
      cached_tokens: 60_000,
      total_tokens: 120_000,
      cost_krw: 0,
      avg_latency_ms: 300,
      first_used_at: "2030-01-20T03:00:00Z",
      last_used_at: "2030-01-29T02:00:00Z",
      price: null,
    },
  ],
  by_key: [
    {
      key_id: "public-key-laptop",
      name: "노트북",
      prefix: "corp_ab12",
      requests: 40_000,
      total_tokens: 9_000_000,
      cost_krw: 160_000,
      last_used_at: "2030-01-30T02:00:00Z",
    },
    {
      key_id: "public-key-ci",
      name: "CI",
      prefix: "corp_cd34",
      requests: 7_912,
      total_tokens: 1_500_000,
      cost_krw: 24_300,
      last_used_at: "2030-01-29T22:00:00Z",
    },
  ],
  by_day_model: days.flatMap((day, index) => [
    {
      day,
      model: "public-large",
      requests: 900,
      total_tokens: 240_000 + (index % 6) * 9_000,
      cost_krw: 5_000,
    },
    {
      day,
      model: "public-small",
      requests: 500,
      total_tokens: 90_000 + (index % 4) * 6_000,
      cost_krw: 1_100,
    },
    { day, model: "기타", requests: 30, total_tokens: 4_000, cost_krw: 0 },
  ]),
};

export function consoleLogRow(index: number) {
  const status = index % 7 === 3 ? 429 : index % 11 === 5 ? 502 : 200;
  return {
    id: "public-request-" + String(index).padStart(3, "0"),
    created_at: new Date(Date.UTC(2030, 0, 30, 1, 0, 0) - index * 61_000).toISOString(),
    model: index % 3 === 0 ? "public-small" : "public-large",
    provider: "공개 공급자",
    endpoint: "/v1/chat/completions",
    status_code: status,
    stream: index % 2 === 0,
    latency_ms: status === 200 ? 600 + index * 13 : 12,
    first_chunk_ms: status === 200 && index % 2 === 0 ? 240 : 0,
    input_tokens: status === 200 ? 900 + index : 0,
    output_tokens: status === 200 ? 300 : 0,
    cached_tokens: status === 200 && index % 4 === 0 ? 400 : 0,
    cost_krw: status === 200 ? 11.6 : 0,
    key_id: index % 2 === 0 ? "public-key-laptop" : "public-key-ci",
    key_name: index % 2 === 0 ? "노트북" : "CI",
    error_code: status === 429 ? "rate_limit_exceeded" : status === 502 ? "upstream_error" : "",
    route_reason: "",
  };
}

const consoleLimits = {
  timezone: "Asia/Seoul",
  month: {
    spent_krw: 184_300,
    projected_krw: 190_400,
    requests: 47_912,
    day_of_month: 30,
    days_in_month: 31,
  },
  quotas: [
    {
      id: "public-quota-global",
      scope: "global",
      scope_label: "",
      period: "monthly",
      limit_tokens: 50_000_000,
      limit_krw: 0,
      used_tokens: 10_500_000,
      used_krw: 0,
      ratio: 0.21,
      resets_at: "2030-02-01T00:00:00+09:00",
      enforced: true,
    },
    {
      id: "public-quota-team",
      scope: "team",
      scope_label: "public-team",
      period: "daily",
      limit_tokens: 0,
      limit_krw: 100_000,
      used_tokens: 0,
      used_krw: 91_000,
      ratio: 0.91,
      resets_at: "2030-01-31T00:00:00+09:00",
      enforced: true,
    },
  ],
  keys: [
    {
      key_id: "public-key-laptop",
      name: "노트북",
      prefix: "corp_ab12",
      budget_limit_krw: 500,
      allowed_models: ["public-large", "public-small"],
      denied_models: [],
      expires_at: "2030-06-01T00:00:00Z",
    },
    {
      key_id: "public-key-ci",
      name: "CI",
      prefix: "corp_cd34",
      budget_limit_krw: 0,
      allowed_models: [],
      denied_models: ["public-large"],
      expires_at: "",
    },
  ],
  team_budgets: [
    {
      team: "public-team",
      monthly_krw: 2_000_000,
      spent_krw: 340_000,
      burn_ratio: 0.17,
      projected_krw: 1_900_000,
      exhaustion_date: "",
    },
  ],
  blocked: {
    last_30d: 3,
    recent: [{ created_at: "2030-01-29T05:00:00Z", model: "public-large", reason: "quota_exceeded" }],
  },
};

const consoleRateLimits = {
  limits: { rpm: 60, tpm: 200_000, enabled: true },
  request: { max_request_bytes: 10_485_760, max_messages: 100, max_output_tokens: 8_192 },
  keys: [
    {
      key_id: "public-key-laptop",
      name: "노트북",
      prefix: "corp_ab12",
      current_rpm: 12,
      current_tpm: 48_000,
    },
    { key_id: "public-key-ci", name: "CI", prefix: "corp_cd34", current_rpm: 0, current_tpm: 0 },
  ],
  observed: {
    window_hours: 24,
    peak_rpm: 41,
    peak_tpm: 150_000,
    peak_at: "2030-01-30T14:00:00+09:00",
    by_hour: hours.map((hour, index) => ({
      hour,
      requests: 100 + ((index * 7) % 12) * 30,
      tokens: 40_000 + index * 9_000,
      peak_rpm: 4 + ((index * 5) % 13) * 3,
      peak_tpm: 20_000 + ((index * 5) % 13) * 10_000,
    })),
  },
  throttled: { last_24h: 2, last_7d: 9 },
};

const consoleCapacity = {
  window_hours: 24,
  models: [
    {
      model: "public-large",
      provider: "공개 공급자",
      status: "healthy",
      requests: 1_800,
      error_rate: 0.004,
      p50_latency_ms: 900,
      p95_latency_ms: 2_400,
      p50_first_chunk_ms: 380,
      output_tokens_per_sec: 62.5,
    },
    {
      model: "public-small",
      provider: "공개 공급자",
      status: "degraded",
      requests: 640,
      error_rate: 0.062,
      p50_latency_ms: 420,
      p95_latency_ms: 5_100,
      p50_first_chunk_ms: 0,
      output_tokens_per_sec: null,
    },
  ],
  by_hour: hours.map((hour, index) => ({
    hour,
    requests: 60 + ((index * 7) % 12) * 14,
    tokens: 20_000 + index * 3_000,
    errors: index % 6 === 0 ? 2 : 0,
    peak_rpm: 3 + ((index * 5) % 13) * 3,
    peak_tpm: 9_000 + ((index * 5) % 13) * 9_000,
  })),
  limits: { rpm: 60, tpm: 200_000, enabled: true },
  headroom: { rpm_ratio: 0.65, tpm_ratio: 0.585 },
};

interface InstallOptions {
  /** Screens outside the console the user may also open; they go under "더 보기". */
  withHome?: boolean;
  /**
   * An administrator (admin:read) who can view the console as a user
   * (admin-user-mode.spec.ts). `previewSupported: false` is a server older than
   * v0.86.188, which ignores `view_as_role`.
   */
  admin?: { previewSupported?: boolean };
}

/** The roles the synthetic server lets an administrator preview. */
export const previewRoles = [
  { id: "developer", label: "개발자" },
  { id: "team_manager", label: "팀 매니저" },
  { id: "auditor", label: "감사 담당" },
];

export async function installUserConsole(page: Page, options: InstallOptions = {}) {
  const admin = options.admin;
  const user = admin
    ? {
        id: "public-admin",
        name: "공개 관리자",
        email: "admin@example.invalid",
        role: "admin",
        roles: ["admin"],
        team_id: "public-team",
        scopes: [
          "admin:read",
          "admin:write",
          "routing:read",
          "observability:read",
          "costs:read",
          "chat:completion",
        ],
      }
    : {
        id: "public-person",
        name: "공개 사용자",
        email: "person@example.invalid",
        role: "developer",
        roles: ["developer"],
        team_id: "public-team",
        scopes: ["chat:completion"],
      };
  const feature = (
    id: string,
    title: string,
    path: string,
    minimum = consoleVersion,
    permission = "",
    available = true,
  ) => ({
    feature_id: id,
    title,
    app_path: path,
    legacy_path: "/admin#/me",
    status: "preview" as const,
    risk_level: "low" as const,
    required_permission: permission,
    read_only: false,
    enabled_roles: [],
    rollout_percent: 100,
    fallback_enabled: false,
    minimum_api_version: minimum,
    available,
  });
  // An administrator also has two administrator screens; a previewed role has neither.
  const registryFor = (adminScreens: boolean, hidden: readonly string[] = []) => [
    ...(admin
      ? [feature("overview", "통합 현황", "/app/overview", "v0.80.0", "admin:read", adminScreens)]
      : []),
    ...(options.withHome === false ? [] : [feature("me.home", "내 홈", "/app/me", "v0.82.0")]),
    ...consoleFeatures.map(([id, title, path]) =>
      feature(id, title, path, consoleVersion, "", !hidden.includes(id)),
    ),
    ...(admin
      ? [
          feature(
            "system.settings",
            "시스템 설정",
            "/app/system/settings",
            "v0.84.0",
            "admin:read",
            adminScreens,
          ),
        ]
      : []),
  ];
  const registry = registryFor(true);
  // A team manager here has no playground or API keys, so a role switch visibly changes the menu.
  const previewFor = (role: string) => {
    const previewRegistry = registryFor(false, role === "team_manager" ? ["my.playground", "my.keys"] : []);
    return {
      role,
      role_label: previewRoles.find(({ id }) => id === role)?.label ?? role,
      scopes: ["chat:completion"],
      allowed_features: previewRegistry.filter((entry) => entry.available).map((entry) => entry.feature_id),
      migration_registry: previewRegistry,
      default_entry: "/app/console",
      roles: previewRoles,
    };
  };
  const bootstrap: UiBootstrapResponse = {
    backend_version: admin ? "v0.86.188" : consoleVersion,
    ui_version: "public-user-console-fixture",
    api_version: "v1",
    ui: {
      enabled: true,
      default_entry: "/app/overview",
      legacy_fallback: true,
      feedback_enabled: false,
      telemetry_enabled: false,
    },
    authentication: {
      enabled: false,
      authenticated: true,
      mode: "open",
      keycloak_enabled: false,
      allow_local_login: true,
      sso_login_url: "/auth/keycloak/login",
      credential_prefixes: ["corp_"],
    },
    user,
    roles: user.roles,
    permissions: user.scopes,
    capabilities: { raw_prompt_view: false },
    allowed_features: registry.filter((entry) => entry.available).map((entry) => entry.feature_id),
    migration_registry: registry,
    system_status: { status: "healthy" },
    legacy_route_map: {},
  };
  const state = {
    usage: consoleUsage as Record<string, unknown>,
    usageStatus: 200,
    limits: consoleLimits as Record<string, unknown>,
    rateLimits: consoleRateLimits as Record<string, unknown>,
    capacity: consoleCapacity as Record<string, unknown>,
    logTotal: 120,
  };
  const reads: { path: string; query: Record<string, string> }[] = [];
  const previewRequests: string[] = [];
  const adminReads: string[] = [];
  const writes: string[] = [];
  const unexpected: string[] = [];
  const errors: string[] = [];
  page.on("pageerror", (error) => errors.push(error.name + ": " + error.message));
  await page.route("**/*", async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const path = url.pathname;
    const method = request.method();
    if (path.startsWith("/app/")) return route.continue();
    const json = (body: unknown, status = 200) => route.fulfill({ json: body, status });
    if (path === "/auth/me") return json({ authenticated: true, user });
    if (path === "/admin/ui-bootstrap") {
      const role = url.searchParams.get("view_as_role");
      if (role === null) return json(bootstrap);
      previewRequests.push(role);
      if (!admin) return json({ error: { message: "forbidden", code: "view_as_forbidden" } }, 403);
      return json(admin.previewSupported === false ? bootstrap : { ...bootstrap, preview: previewFor(role) });
    }
    if (path === "/health") return json({ status: "ok" });
    if (method !== "GET") {
      writes.push(method + " " + path);
      // Screens owned by other specs may write (mark a notice read, send feedback).
      if (path.startsWith("/me/notices/") || path === "/me/feedback") return json({ read: true }, 200);
      unexpected.push(method + " " + path);
      return json({ error: { message: "unexpected fixture request" } }, 500);
    }
    if (path.startsWith("/me/")) {
      const query = Object.fromEntries(url.searchParams.entries());
      reads.push({ path, query });
      if (path === "/me/usage") {
        if (state.usageStatus !== 200)
          return json({ error: { message: "public failure" } }, state.usageStatus);
        return json(state.usage);
      }
      if (path === "/me/limits") return json(state.limits);
      if (path === "/me/rate-limits") return json(state.rateLimits);
      if (path === "/me/capacity")
        return json({ ...state.capacity, window_hours: Number(query.hours ?? 24) });
      if (path === "/me/logs") {
        const limit = Number(query.limit ?? 50);
        const start = query.cursor ? Number(query.cursor.replace("public-cursor-", "")) : 0;
        let rows = Array.from({ length: state.logTotal }, (_, index) => consoleLogRow(index));
        if (query.status === "ok") rows = rows.filter((row) => row.status_code === 200);
        if (query.status === "blocked") rows = rows.filter((row) => row.status_code === 429);
        if (query.status === "error") rows = rows.filter((row) => row.status_code >= 500);
        if (query.model) rows = rows.filter((row) => row.model === query.model);
        if (query.key_id) rows = rows.filter((row) => row.key_id === query.key_id);
        if (query.q) rows = rows.filter((row) => row.id.startsWith(query.q ?? ""));
        const pageRows = rows.slice(start, start + limit);
        return json({
          rows: pageRows,
          limit,
          next_cursor: start + limit < rows.length ? "public-cursor-" + (start + limit) : "",
          period: { from: query.from ?? "2030-01-24", to: query.to ?? "2030-01-30", timezone: "Asia/Seoul" },
        });
      }
      if (path === "/me/logs.csv")
        return route.fulfill({
          status: 200,
          contentType: "text/csv",
          body: "id,created_at,model,status_code\npublic-request-000,2030-01-30T01:00:00Z,public-small,200\n",
        });
      if (/^\/me\/requests\/[^/]+\/receipt$/u.test(path))
        return json({
          request_id: decodeURIComponent(path.split("/")[3] ?? ""),
          created_at: "2030-01-30T01:00:00Z",
          model: "public-large",
          provider: "공개 공급자",
          endpoint: "/v1/chat/completions",
          status_code: 200,
          latency_ms: 420,
          tokens: { prompt: 900, completion: 300, total: 1200, cached: 600 },
          cost_krw: 24,
          cache_hit: true,
          blocked: false,
          policy: [],
          mcp_used: false,
          mcp_tools: [],
          skill_used: false,
          skills: [],
        });
      // Screens owned by other specs: answer with an empty, well-formed result.
      if (path === "/me/notices") return json({ rows: [], unread: 0 });
      if (path === "/me/feedback") return json({ rows: [], count: 0 });
      if (path === "/me/keys") return json({ api_keys: [] });
      if (path === "/me/playground/models")
        return json({ can_chat: false, reason: "no_key", models: [], default_model: "", keys: [] });
      return json({});
    }
    // The administrator's own screens: an empty answer is enough for these specs.
    if (admin && path.startsWith("/admin/")) {
      adminReads.push(path);
      return json({});
    }
    unexpected.push(method + " " + path);
    return json({ error: { message: "unexpected fixture request" } }, 500);
  });
  return {
    state,
    reads,
    previewRequests,
    adminReads,
    writes,
    user,
    check: () => {
      expect(unexpected).toEqual([]);
      expect(errors).toEqual([]);
    },
  };
}
