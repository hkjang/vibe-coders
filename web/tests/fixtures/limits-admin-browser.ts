import { expect, type Page } from "@playwright/test";
import type { UiBootstrapResponse } from "../../src/shared/api/generated";

// Browser fixture of the limit administration screen (finops.limits). Everything is
// synthetic and held in memory; a change writes the target's own settings, and the
// next read reports them, as the gateway does.

const version = "v0.86.188";

interface Own {
  daily: { limit_tokens: number; limit_krw: number; enabled: boolean } | null;
  monthly: { limit_tokens: number; limit_krw: number; enabled: boolean } | null;
  rate_override: {
    rpm: number | null;
    tpm: number | null;
    note: string;
    updated_by: string;
    updated_at: string;
  } | null;
  budget_limit_krw: number | null;
}

interface Target {
  id: string;
  label: string;
  used: number;
  own: Own;
  revision: number;
}

const defaults = { key_rpm: 60, key_tpm: 0 };

function rateOf(own: Own, inherited: number) {
  const rpm = own.rate_override?.rpm;
  return {
    rpm: rpm === null || rpm === undefined ? inherited : rpm,
    tpm: 0,
    rpm_source: rpm === null || rpm === undefined ? "default" : "user",
    tpm_source: "default",
    user_rpm: rpm ?? 0,
    user_tpm: 0,
    inherited_rpm: inherited,
    inherited_tpm: 0,
    override: own.rate_override,
    current_rpm: 4,
    current_tpm: 900,
    throttled_24h: 2,
  };
}

function quotasOf(target: Target, scope: string) {
  return target.own.monthly
    ? [
        {
          id: `q_${target.id}`,
          scope,
          scope_value: target.id,
          scope_label: target.label,
          period: "monthly",
          limit_tokens: target.own.monthly.limit_tokens,
          limit_krw: target.own.monthly.limit_krw,
          used_tokens: 12_000,
          used_krw: target.used,
          ratio: target.own.monthly.limit_krw > 0 ? target.used / target.own.monthly.limit_krw : 0,
          resets_at: "2030-01-31T15:00:00Z",
          own: true,
        },
      ]
    : [];
}

export async function installLimitsAdmin(page: Page, options: { readonly?: boolean } = {}) {
  const scopes = options.readonly ? ["admin:read"] : ["admin:read", "admin:write"];
  const user = {
    id: "public-admin",
    name: "공개 관리자",
    email: "admin@example.invalid",
    role: options.readonly ? "readonly_admin" : "admin",
    roles: [options.readonly ? "readonly_admin" : "admin"],
    team_id: "",
    scopes,
  };
  const feature = {
    feature_id: "finops.limits",
    title: "한도 관리",
    app_path: "/app/finops/limits",
    legacy_path: "/admin#/billing",
    status: "preview" as const,
    risk_level: "high" as const,
    required_permission: "admin:read",
    read_only: false,
    enabled_roles: [],
    rollout_percent: 100,
    fallback_enabled: false,
    minimum_api_version: version,
    available: true,
  };
  const bootstrap: UiBootstrapResponse = {
    backend_version: version,
    ui_version: "public-limits-fixture",
    api_version: "v1",
    ui: {
      enabled: true,
      default_entry: "/app/finops/limits",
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
    permissions: scopes,
    capabilities: { raw_prompt_view: false },
    allowed_features: [feature.feature_id],
    migration_registry: [feature],
    system_status: { status: "healthy" },
    legacy_route_map: {},
  };

  const empty = (): Own => ({ daily: null, monthly: null, rate_override: null, budget_limit_krw: null });
  const users: Target[] = [
    {
      id: "user-kim",
      label: "kim@example.invalid",
      used: 41_000,
      own: { ...empty(), monthly: { limit_tokens: 0, limit_krw: 50_000, enabled: true } },
      revision: 1,
    },
    { id: "user-lee", label: "lee@example.invalid", used: 2_000, own: empty(), revision: 1 },
  ];
  const keys: Target[] = [
    {
      id: "key-kim-laptop",
      label: "노트북",
      used: 30_000,
      own: { ...empty(), budget_limit_krw: 0 },
      revision: 1,
    },
    {
      id: "key-kim-ci",
      label: "CI 파이프라인",
      used: 11_000,
      own: { ...empty(), budget_limit_krw: 0 },
      revision: 1,
    },
    {
      id: "key-lee-dev",
      label: "개발 서버",
      used: 2_000,
      own: { ...empty(), budget_limit_krw: 500 },
      revision: 1,
    },
  ];
  const ownerOf = (key: Target) => (key.id.startsWith("key-kim") ? users[0] : users[1]) as Target;

  const userRow = (target: Target) => ({
    user: {
      id: target.id,
      email: target.label,
      name: target.id === "user-kim" ? "김개발" : "이운영",
      role: "developer",
      status: "active",
      team_id: "team-platform",
      team_name: "플랫폼팀",
    },
    key_count: keys.filter((key) => ownerOf(key) === target).length,
    month_spend_krw: target.used,
    quotas: quotasOf(target, "user"),
    spend_ratio: target.own.monthly ? target.used / target.own.monthly.limit_krw : null,
    rate_limit: rateOf(target.own, defaults.key_rpm),
  });
  const keyRow = (target: Target) => {
    const owner = ownerOf(target);
    const ownerRpm = owner.own.rate_override?.rpm;
    const inherited = ownerRpm ?? defaults.key_rpm;
    const rate = rateOf(target.own, inherited);
    if (!target.own.rate_override && ownerRpm !== null && ownerRpm !== undefined) rate.rpm_source = "user";
    if (target.own.rate_override?.rpm !== null && target.own.rate_override?.rpm !== undefined)
      rate.rpm_source = "api_key";
    return {
      key: {
        id: target.id,
        name: target.label,
        prefix: `corp_${target.id.slice(4, 8)}…`,
        status: "active",
        owner: owner.label,
        team: "team-platform",
        team_name: "플랫폼팀",
        user_id: owner.id,
        user_email: owner.label,
        user_name: "",
        budget_limit_krw: target.own.budget_limit_krw ?? 0,
        allowed_models: [],
        denied_models: [],
        expires_at: "",
        created_at: "2030-01-01T00:00:00Z",
      },
      month_spend_krw: target.used,
      quotas: quotasOf(target, "api_key"),
      spend_ratio: target.own.monthly ? target.used / target.own.monthly.limit_krw : null,
      rate_limit: rate,
    };
  };
  const detail = (scope: "user" | "api_key", target: Target) => ({
    scope,
    id: target.id,
    label: target.label,
    row: scope === "user" ? userRow(target) : keyRow(target),
    own: target.own,
    revision: `rev-${String(target.revision)}`,
    defaults,
    ...(scope === "user"
      ? {
          keys: keys
            .filter((key) => ownerOf(key) === target)
            .map((key) => ({ id: key.id, name: key.label, team: "team-platform", status: "active" })),
        }
      : {}),
  });
  type Change = {
    revision?: string;
    daily?: { limit_tokens?: number; limit_krw?: number } | null;
    monthly?: { limit_tokens?: number; limit_krw?: number } | null;
    rpm?: { mode: string; value?: number };
    tpm?: { mode: string; value?: number };
    budget_limit_krw?: number;
    note?: string;
  };
  const apply = (own: Own, change: Change): Own => {
    const next: Own = { ...own };
    const quota = (value: Change["daily"]) =>
      value && ((value.limit_tokens ?? 0) > 0 || (value.limit_krw ?? 0) > 0)
        ? { limit_tokens: value.limit_tokens ?? 0, limit_krw: value.limit_krw ?? 0, enabled: true }
        : null;
    if ("daily" in change) next.daily = quota(change.daily);
    if ("monthly" in change) next.monthly = quota(change.monthly);
    const dim = (value: Change["rpm"], current: number | null) =>
      value === undefined
        ? current
        : value.mode === "inherit"
          ? null
          : value.mode === "unlimited"
            ? 0
            : (value.value ?? null);
    if (change.rpm || change.tpm || change.note !== undefined) {
      const rpm = dim(change.rpm, own.rate_override?.rpm ?? null);
      const tpm = dim(change.tpm, own.rate_override?.tpm ?? null);
      next.rate_override =
        rpm === null && tpm === null
          ? null
          : {
              rpm,
              tpm,
              note: change.note ?? own.rate_override?.note ?? "",
              updated_by: "admin@example.invalid",
              updated_at: "2030-01-05T00:00:00Z",
            };
    }
    if (change.budget_limit_krw !== undefined) next.budget_limit_krw = change.budget_limit_krw;
    return next;
  };

  const writes: { method: string; path: string; body: unknown }[] = [];
  const unexpected: string[] = [];
  const errors: string[] = [];
  page.on("pageerror", (error) => errors.push(`${error.name}: ${error.message}`));

  await page.route("**/*", async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const path = url.pathname;
    const method = request.method();
    if (path.startsWith("/app/")) return route.continue();
    const json = (body: unknown, status = 200) => route.fulfill({ json: body, status });
    if (path === "/auth/me") return json({ authenticated: true, user });
    if (path === "/admin/ui-bootstrap") return json(bootstrap);
    if (path === "/health") return json({ status: "ok" });
    if (method === "GET") {
      if (path === "/admin/teams")
        return json({ teams: [], auth_teams: [{ id: "team-platform", name: "플랫폼팀" }] });
      const page = (rows: unknown[]) => ({ rows, total: rows.length, limit: 25, offset: 0, defaults });
      if (path === "/admin/limits/users") return json(page(users.map(userRow)));
      if (path === "/admin/limits/keys") {
        const owner = url.searchParams.get("user");
        return json(page(keys.filter((key) => !owner || ownerOf(key).id === owner).map(keyRow)));
      }
      if (path === "/admin/limits/defaults")
        return json({
          rate: { ...defaults, key_rpm_source: "admin", key_tpm_source: "env" },
          own: empty(),
          quotas: [],
          revision: "defaults-1",
          users_without_override: users.filter((u) => !u.own.rate_override).length,
          overrides: { users: users.filter((u) => u.own.rate_override).length, keys: 0 },
          reload_interval_seconds: 30,
        });
      const one = /^\/admin\/limits\/(users|keys)\/([^/]+)$/u.exec(path);
      if (one) {
        const scope = one[1] === "users" ? "user" : "api_key";
        const target = (scope === "user" ? users : keys).find(
          (t) => t.id === decodeURIComponent(one[2] ?? ""),
        );
        if (!target) return json({ error: { message: "not found", code: "limit_target_not_found" } }, 404);
        return json(detail(scope, target));
      }
    } else {
      const body = request.postDataJSON() as Record<string, unknown>;
      writes.push({ method, path, body });
      const one = /^\/admin\/limits\/(users|keys)\/([^/]+)$/u.exec(path);
      if (method === "PUT" && one) {
        const scope = one[1] === "users" ? "user" : "api_key";
        const target = (scope === "user" ? users : keys).find(
          (t) => t.id === decodeURIComponent(one[2] ?? ""),
        );
        if (!target) return json({ error: { message: "not found", code: "limit_target_not_found" } }, 404);
        if (body.revision !== `rev-${String(target.revision)}`)
          return json({ error: { message: "changed", code: "limit_conflict" } }, 409);
        target.own = apply(target.own, body as Change);
        target.revision += 1;
        return json(detail(scope, target));
      }
      if (method === "POST" && path === "/admin/limits/bulk") {
        const input = body as { scope: string; ids: string[]; change: Change; dry_run: boolean };
        const list = input.scope === "user" ? users : keys;
        const targets = input.ids.map((id) => list.find((t) => t.id === id) as Target);
        const results = targets.map((target) => {
          const after = apply(target.own, input.change);
          const row = {
            id: target.id,
            label: target.label,
            changed: JSON.stringify(after) !== JSON.stringify(target.own),
            before: target.own,
            after,
          };
          if (!input.dry_run) {
            target.own = after;
            target.revision += 1;
          }
          return row;
        });
        return json({
          dry_run: input.dry_run,
          scope: input.scope,
          affected: results.length,
          changed: results.filter((r) => r.changed).length,
          targets: results,
        });
      }
    }
    unexpected.push(`${method} ${path}`);
    return json({ error: { message: "unexpected fixture request" } }, 500);
  });

  return {
    users,
    keys,
    writes,
    check: () => {
      expect(unexpected).toEqual([]);
      expect(errors).toEqual([]);
    },
  };
}
