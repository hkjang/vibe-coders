import { describe, expect, it } from "vitest";

import {
  featureByPath,
  isAppFeatureImplemented,
  migrationRegistry,
  registryFromBootstrap,
  resolveFeature,
  rolloutBucket,
  versionAtLeast,
} from "@/config/migration-registry";
import type { AuthUser } from "@/shared/api/schemas";
import type { UIBootstrapFeature } from "@/shared/api/schemas";

const operator: AuthUser = {
  id: "operator-1",
  email: "operator@example.test",
  role: "operator",
  roles: ["operator"],
  team_id: "ops",
  scopes: ["admin:read"],
  features: {},
};

const gatewayAdmin: AuthUser = {
  ...operator,
  role: "admin",
  roles: ["admin"],
};

const legacyOnlyAdmin: AuthUser = {
  ...operator,
  role: "ops_admin",
  roles: ["ops_admin"],
};

describe("migration registry", () => {
  it("does not poll stored personal recommendations against an older generating endpoint", () => {
    const feature = migrationRegistry.find((candidate) => candidate.featureId === "me.home");
    if (!feature) throw new Error("personal feature is missing");
    const oldServer: UIBootstrapFeature = {
      feature_id: feature.featureId,
      title: feature.title,
      app_path: feature.appPath,
      legacy_path: feature.legacyPath,
      status: "preview",
      risk_level: "low",
      required_permission: "",
      read_only: false,
      enabled_roles: [],
      rollout_percent: 100,
      fallback_enabled: true,
      minimum_api_version: "v0.84.0",
      available: true,
    };
    const resolved = registryFromBootstrap([oldServer])[0];
    if (!resolved) throw new Error("personal feature not resolved");
    expect(resolved.minimumApiVersion).toBe("v0.86.71");
    expect(resolveFeature(resolved, gatewayAdmin, "v0.86.70")).toMatchObject({
      status: "legacy",
      reason: "api_version",
    });
    expect(resolveFeature(resolved, gatewayAdmin, "v0.86.71")).toMatchObject({
      permitted: true,
      status: "preview",
    });
  });
  it("requires provider impact and masked round-trip contracts despite older server availability", () => {
    const fallback = migrationRegistry.find((feature) => feature.featureId === "gateway.providers");
    if (!fallback) throw new Error("provider registry entry is missing");
    const [feature] = registryFromBootstrap([
      {
        feature_id: fallback.featureId,
        title: fallback.title,
        app_path: fallback.appPath,
        legacy_path: fallback.legacyPath,
        status: fallback.status,
        risk_level: fallback.riskLevel,
        required_permission: fallback.requiredPermission,
        read_only: false,
        enabled_roles: [],
        rollout_percent: 100,
        fallback_enabled: true,
        minimum_api_version: "v0.84.0",
        available: true,
      },
    ]);
    if (!feature) throw new Error("provider feature is missing");
    expect(feature.minimumApiVersion).toBe("v0.86.10");
    for (const candidate of [feature, fallback]) {
      expect(resolveFeature(candidate, gatewayAdmin, "v0.86.9")).toMatchObject({
        status: "legacy",
        readOnly: true,
        reason: "api_version",
      });
      expect(resolveFeature(candidate, gatewayAdmin, "v0.86.10")).toMatchObject({
        status: "preview",
        readOnly: false,
      });
    }
  });

  it("requires the settings rollback CAS contract even when an older server advertises availability", () => {
    const fallback = migrationRegistry.find((feature) => feature.featureId === "system.settings");
    if (!fallback) throw new Error("settings registry entry is missing");
    const [feature] = registryFromBootstrap([
      {
        feature_id: fallback.featureId,
        title: fallback.title,
        app_path: fallback.appPath,
        legacy_path: fallback.legacyPath,
        status: fallback.status,
        risk_level: fallback.riskLevel,
        required_permission: fallback.requiredPermission,
        read_only: false,
        enabled_roles: [],
        rollout_percent: 100,
        fallback_enabled: true,
        minimum_api_version: "v0.84.0",
        available: true,
      },
    ]);
    if (!feature) throw new Error("settings feature is missing");
    expect(feature.minimumApiVersion).toBe("v0.86.6");
    expect(resolveFeature(feature, gatewayAdmin, "v0.86.5")).toMatchObject({
      status: "legacy",
      readOnly: true,
      reason: "api_version",
    });
    expect(resolveFeature(feature, gatewayAdmin, "v0.86.6")).toMatchObject({
      status: "preview",
      readOnly: false,
    });
    expect(resolveFeature(fallback, gatewayAdmin, "v0.86.5")).toMatchObject({
      status: "legacy",
      reason: "api_version",
    });
  });

  const serverContract = [
    ["overview", "/app/overview"],
    ["me.home", "/app/me"],
    ["my.dashboard", "/app/console"],
    ["my.playground", "/app/console/playground"],
    ["my.keys", "/app/console/keys"],
    ["my.usage", "/app/console/usage"],
    ["my.cost", "/app/console/cost"],
    ["my.capacity", "/app/console/capacity"],
    ["my.logs", "/app/console/logs"],
    ["my.spend_limits", "/app/console/limits"],
    ["my.rate_limits", "/app/console/rate-limits"],
    ["my.notices", "/app/console/notices"],
    ["my.feedback", "/app/console/feedback"],
    ["my.contact", "/app/console/contact"],
    ["my.docs", "/app/console/docs"],
    ["team.home", "/app/team"],
    ["gateway.health", "/app/gateway/health"],
    ["gateway.providers", "/app/gateway/providers"],
    ["gateway.models", "/app/gateway/models"],
    ["gateway.chat", "/app/gateway/chat"],
    ["routing.rules", "/app/routing/rules"],
    ["routing.dynamic", "/app/routing/dynamic"],
    ["observability.requests", "/app/observability/requests"],
    ["observability.traces", "/app/observability/traces"],
    ["observability.sessions", "/app/observability/sessions"],
    ["observability.io", "/app/observability/io"],
    ["observability.xview", "/app/observability/xview"],
    ["observability.llm", "/app/observability/llm"],
    ["observability.probes", "/app/observability/probes"],
    ["prompts.lab", "/app/prompts/lab"],
    ["prompts.library", "/app/prompts/library"],
    ["prompts.regression", "/app/prompts/regression"],
    ["access.users", "/app/access/users"],
    ["access.itsm_sr", "/app/access/itsm-sr"],
    ["governance.policies", "/app/governance/policies"],
    ["governance.remediation", "/app/governance/remediation"],
    ["governance.reports", "/app/governance/reports"],
    ["governance.assets", "/app/governance/assets"],
    ["mcp.overview", "/app/mcp"],
    ["mcp.gateway", "/app/mcp-gateway"],
    ["agents.registry", "/app/agents/registry"],
    ["agents.workflows", "/app/agents/workflows"],
    ["agents.apps", "/app/agents/apps"],
    ["agents.skills", "/app/agents/skills"],
    ["text2sql.overview", "/app/text2sql"],
    ["data.warehouse", "/app/data/warehouse"],
    ["data.products", "/app/data/products"],
    ["insights.usage", "/app/insights/usage"],
    ["insights.classification", "/app/insights/classification"],
    ["finops.overview", "/app/finops"],
    ["security.overview", "/app/security"],
    ["security.dlp", "/app/dlp"],
    ["security.redteam", "/app/redteam"],
    ["security.sandbox", "/app/sandbox"],
    ["system.health", "/app/system/health"],
    ["system.secrets", "/app/system/secrets"],
    ["system.settings", "/app/system/settings"],
    ["system.support", "/app/system/support"],
    ["finops.limits", "/app/finops/limits"],
  ] as const;

  it("compares release versions numerically", () => {
    expect(versionAtLeast("v0.80.0", "v0.79.8")).toBe(true);
    expect(versionAtLeast("v0.79.7", "v0.79.8")).toBe(false);
    expect(versionAtLeast("v0.83.0-rc.1", "v0.83.0")).toBe(false);
    expect(versionAtLeast("v0.83.0", "v0.83.0-rc.1")).toBe(true);
    expect(versionAtLeast("v0.83.0-rc.2", "v0.83.0-rc.1")).toBe(true);
    expect(versionAtLeast("not-a-version.999", "v0.83.0")).toBe(false);
    expect(versionAtLeast("v0.83.0-01", "v0.83.0")).toBe(false);
  });

  it("uses a deterministic rollout bucket", () => {
    expect(rolloutBucket("user-1", "overview")).toBe(rolloutBucket("user-1", "overview"));
    expect(rolloutBucket("user-1", "overview")).toBeGreaterThanOrEqual(0);
    expect(rolloutBucket("user-1", "overview")).toBeLessThan(100);
  });

  it("denies a feature when the effective permission is missing", () => {
    const routing = migrationRegistry.find((feature) => feature.featureId === "routing.rules");
    if (!routing) throw new Error("routing.rules fixture is missing");
    const effective = resolveFeature(routing, operator, "v0.80.0");
    expect(effective.permitted).toBe(false);
    expect(effective.reason).toBe("routing:read");
  });

  it("maps nested client-side routes back to a registry feature", () => {
    expect(featureByPath("/routing/rules/decision-1")?.featureId).toBe("routing.rules");
    expect(featureByPath("/routing/dynamic/drt_0123")?.featureId).toBe("routing.dynamic");
    // The console dashboard at /app/console is a prefix of every other console screen.
    expect(featureByPath("/console")?.featureId).toBe("my.dashboard");
    expect(featureByPath("/console/usage")?.featureId).toBe("my.usage");
    expect(featureByPath("/app/console/rate-limits")?.featureId).toBe("my.rate_limits");
  });

  it("exposes the Provider and Models catalog previews to the gateway roles", () => {
    for (const featureId of ["gateway.providers", "gateway.models"] as const) {
      const feature = migrationRegistry.find((candidate) => candidate.featureId === featureId);
      if (!feature) throw new Error(`${featureId} fixture is missing`);

      expect(feature).toMatchObject({
        status: "preview",
        legacyPath: featureId === "gateway.providers" ? "/admin#/settings" : "/admin#/model-contracts",
        requiredPermission: "admin:read",
        readOnly: false,
        enabledRoles: ["super_admin", "admin", "ai_admin"],
        rolloutPercent: 100,
        fallbackEnabled: true,
        minimumApiVersion: featureId === "gateway.providers" ? "v0.86.10" : "v0.84.0",
      });
      expect(isAppFeatureImplemented(feature.featureId)).toBe(true);
      expect(resolveFeature(feature, gatewayAdmin, feature.minimumApiVersion)).toMatchObject({
        permitted: true,
        status: "preview",
        readOnly: false,
      });
      // A backend older than the screen's contract keeps the operator on Legacy.
      expect(resolveFeature(feature, gatewayAdmin, "v0.83.2")).toMatchObject({
        permitted: true,
        status: "legacy",
        readOnly: true,
        reason: "api_version",
      });
    }
  });

  it("exposes the request explorer only to the admin-read preview cohort", () => {
    const feature = migrationRegistry.find((candidate) => candidate.featureId === "observability.requests");
    if (!feature) throw new Error("observability.requests fixture is missing");
    expect(feature).toMatchObject({
      status: "preview",
      requiredPermission: "admin:read",
      readOnly: false,
      enabledRoles: [
        "super_admin",
        "admin",
        "ops_admin",
        "ai_admin",
        "security_admin",
        "billing_admin",
        "readonly_admin",
      ],
      rolloutPercent: 100,
      minimumApiVersion: "v0.83.0",
    });
    expect(isAppFeatureImplemented(feature.featureId)).toBe(true);
    expect(resolveFeature(feature, gatewayAdmin, "v0.82.2")).toMatchObject({
      permitted: true,
      status: "legacy",
      readOnly: true,
      reason: "api_version",
    });
    expect(resolveFeature(feature, gatewayAdmin, "v0.83.0-rc.1")).toMatchObject({
      permitted: true,
      status: "legacy",
      reason: "api_version",
    });
    expect(resolveFeature(feature, gatewayAdmin, "v0.83.0")).toMatchObject({
      permitted: true,
      status: "preview",
      readOnly: false,
    });
    expect(
      resolveFeature(feature, { ...gatewayAdmin, role: "viewer", roles: ["viewer"] }, "v0.83.0"),
    ).toMatchObject({
      permitted: true,
      status: "legacy",
      reason: "legacy_fallback",
    });
  });

  it("exposes the request-level trace explorer only to the admin-read preview cohort", () => {
    const feature = migrationRegistry.find((candidate) => candidate.featureId === "observability.traces");
    if (!feature) throw new Error("observability.traces fixture is missing");
    expect(feature).toMatchObject({
      status: "preview_read_only",
      requiredPermission: "admin:read",
      readOnly: true,
      enabledRoles: [
        "super_admin",
        "admin",
        "ops_admin",
        "ai_admin",
        "security_admin",
        "billing_admin",
        "readonly_admin",
      ],
      rolloutPercent: 100,
      minimumApiVersion: "v0.83.0",
    });
    expect(isAppFeatureImplemented(feature.featureId)).toBe(true);
    expect(resolveFeature(feature, gatewayAdmin, "v0.83.0")).toMatchObject({
      permitted: true,
      status: "preview_read_only",
      readOnly: true,
    });
    expect(
      resolveFeature(
        feature,
        {
          ...gatewayAdmin,
          role: "developer",
          roles: ["developer"],
          scopes: ["observability:read"],
        },
        "v0.83.0",
      ),
    ).toMatchObject({ permitted: false, status: "preview_read_only", reason: "admin:read" });
  });

  it("keeps Legacy access when a permitted role is outside the local Preview cohort", () => {
    for (const featureId of ["gateway.providers", "gateway.models"] as const) {
      const feature = migrationRegistry.find((candidate) => candidate.featureId === featureId);
      if (!feature) throw new Error(`${featureId} fixture is missing`);

      expect(resolveFeature(feature, legacyOnlyAdmin, "v0.82.0")).toMatchObject({
        permitted: true,
        status: "legacy",
        readOnly: true,
        reason: "legacy_fallback",
      });
      expect(resolveFeature(feature, legacyOnlyAdmin, "v0.82.0", { legacyFallback: false })).toMatchObject({
        permitted: false,
        status: "hidden",
        reason: "preview_role",
      });
    }
  });

  it.each([true, undefined])(
    "does not revive retired Legacy fallback with an incompatible API (server=%s)",
    (serverAvailable) => {
      const feature = migrationRegistry.find((entry) => entry.featureId === "overview");
      if (!feature) throw new Error("Missing overview fixture");
      expect(
        resolveFeature(
          { ...feature, status: "retired", minimumApiVersion: "v9.0.0", serverAvailable },
          operator,
          "v0.80.0",
        ),
      ).toMatchObject({
        status: "retired",
        permitted: false,
        reason: "api_version",
      });
    },
  );

  it("keeps an implemented Retired feature available only in the app", () => {
    const overview = migrationRegistry.find((feature) => feature.featureId === "overview");
    if (!overview) throw new Error("overview fixture is missing");
    const effective = resolveFeature(
      { ...overview, status: "retired", serverAvailable: true },
      operator,
      "v0.80.0",
    );
    expect(effective).toMatchObject({ permitted: true, status: "retired" });
  });

  it("fails closed when an unimplemented feature is Retired or Legacy fallback is disabled", () => {
    // A synthetic feature keeps this behavioural test independent of which real
    // screens this build happens to own: every registry entry becomes implemented
    // as the migration proceeds, and the fail-closed rule must still hold.
    const template = migrationRegistry[0];
    if (!template) throw new Error("registry is empty");
    const unimplemented = { ...template, featureId: "example.never-implemented" };
    expect(
      resolveFeature({ ...unimplemented, status: "retired", serverAvailable: true }, operator, "v0.80.0"),
    ).toMatchObject({ permitted: false, reason: "ui_not_implemented" });
    expect(
      resolveFeature({ ...unimplemented, status: "legacy" }, gatewayAdmin, "v0.82.0", {
        legacyFallback: false,
      }),
    ).toMatchObject({ permitted: false, reason: "legacy_fallback_disabled" });
  });

  it("keeps every fallback ID and path aligned with the authoritative server registry", () => {
    expect(migrationRegistry.map(({ featureId, appPath }) => [featureId, appPath])).toEqual(serverContract);
    const payload: UIBootstrapFeature[] = serverContract.map(([featureId, appPath]) => {
      const fallback = migrationRegistry.find((feature) => feature.featureId === featureId);
      if (!fallback) throw new Error(`missing fallback feature ${featureId}`);
      return {
        feature_id: featureId,
        title: fallback.title,
        app_path: appPath,
        legacy_path: fallback.legacyPath,
        status: fallback.status,
        risk_level: fallback.riskLevel,
        required_permission: fallback.requiredPermission ?? "",
        read_only: fallback.readOnly,
        enabled_roles: [...fallback.enabledRoles],
        rollout_percent: fallback.rolloutPercent,
        fallback_enabled: fallback.fallbackEnabled,
        minimum_api_version: fallback.minimumApiVersion,
        available: true,
      };
    });
    expect(registryFromBootstrap(payload).map(({ featureId, appPath }) => [featureId, appPath])).toEqual(
      serverContract,
    );
  });

  it("keeps the UI contract as the minimum during a rolling backend deployment", () => {
    const fallback = migrationRegistry.find((feature) => feature.featureId === "observability.requests");
    if (!fallback) throw new Error("observability.requests fixture is missing");
    const [feature] = registryFromBootstrap([
      {
        feature_id: fallback.featureId,
        title: fallback.title,
        app_path: fallback.appPath,
        legacy_path: fallback.legacyPath,
        status: fallback.status,
        risk_level: fallback.riskLevel,
        required_permission: fallback.requiredPermission ?? "",
        read_only: fallback.readOnly,
        enabled_roles: [...fallback.enabledRoles],
        rollout_percent: fallback.rolloutPercent,
        fallback_enabled: fallback.fallbackEnabled,
        minimum_api_version: "v0.82.1",
        available: true,
      },
    ]);
    if (!feature) throw new Error("runtime request explorer feature is missing");

    expect(feature.minimumApiVersion).toBe("v0.83.0");
    expect(resolveFeature(feature, gatewayAdmin, "v0.82.2")).toMatchObject({
      permitted: true,
      status: "legacy",
      readOnly: true,
      reason: "api_version",
    });
    expect(resolveFeature(feature, gatewayAdmin, "v0.83.0")).toMatchObject({
      permitted: true,
      status: "preview",
      readOnly: false,
    });
  });
});
