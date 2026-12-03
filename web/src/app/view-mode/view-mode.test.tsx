import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes, useLocation } from "react-router";
import { beforeEach, describe, expect, it, vi } from "vitest";

import type { AuthContextValue } from "@/app/auth/AuthProvider";
import { FeatureRoute } from "@/app/guards/FeatureRoute";
import { AppShell } from "@/app/layouts/AppShell";
import { DefaultEntryRedirect } from "@/app/router/DefaultEntryRedirect";
import { migrationRegistry, type MigrationFeature } from "@/config/migration-registry";
import { apiClient } from "@/shared/api/client";
import { endpoints } from "@/shared/api/endpoints";
import { AppError } from "@/shared/api/error";
import type { UIBootstrapFeature, UIViewPreview } from "@/shared/api/schemas";
import { usePreferences } from "@/shared/stores/preferences";

import { isUserModeActive, userModeAuth, viewRoleLabel, withoutAdminScopes } from "./view-mode";

const adminScopes = ["admin:read", "routing:read", "observability:read", "costs:read", "security:read"];

const runtime = vi.hoisted(() => ({
  scopes: [] as string[],
  role: "admin",
  /** "preview": answer view_as_role; "old": an older server without previews; "refuse": 400. */
  server: "preview" as "preview" | "old" | "refuse",
}));

function baseAuth(): AuthContextValue {
  return {
    mode: "authenticated",
    user: {
      id: "admin-1",
      email: "admin@example.test",
      name: "Admin",
      role: runtime.role,
      roles: [runtime.role],
      team_id: "platform",
      scopes: runtime.scopes,
      features: {},
    },
    backendVersion: "v0.86.188",
    uiVersion: "test",
    apiVersion: "v1",
    sso: {
      keycloak_enabled: false,
      allow_local_login: true,
      login_url: "/auth/keycloak/login",
      auto_login: false,
    },
    authenticationMode: "session",
    uiEnabled: true,
    defaultEntry: "/app/overview",
    legacyFallback: true,
    telemetryEnabled: false,
    credentialPrefixes: ["vc_sk_"],
    capabilities: { raw_prompt_view: true },
    features: migrationRegistry,
    login: vi.fn(),
    logout: vi.fn(),
    retry: vi.fn(),
    setLegacyToken: vi.fn(),
  };
}

// The real `useAuth` reads the user-mode override first; this mock does the same.
vi.mock("@/app/auth/AuthProvider", async () => {
  const { useContext } = await import("react");
  const { AuthViewContext } = await import("@/app/auth/auth-view-context");
  return { useAuth: () => useContext(AuthViewContext) ?? baseAuth() };
});

const byId = (id: string): MigrationFeature => {
  const feature = migrationRegistry.find((candidate) => candidate.featureId === id);
  if (!feature) throw new Error(id);
  return feature;
};

function bootstrapFeatures(available: ReadonlySet<string>): UIBootstrapFeature[] {
  return migrationRegistry.map((feature) => ({
    feature_id: feature.featureId,
    title: feature.title,
    app_path: feature.appPath,
    legacy_path: feature.legacyPath,
    status: feature.status,
    risk_level: feature.riskLevel,
    required_permission: feature.requiredPermission ?? "",
    read_only: feature.readOnly,
    enabled_roles: [...feature.enabledRoles],
    rollout_percent: 100,
    fallback_enabled: false,
    minimum_api_version: feature.minimumApiVersion,
    available: available.has(feature.featureId),
  }));
}

const consoleIds = migrationRegistry.map((feature) => feature.featureId).filter((id) => id.startsWith("my."));
const roles = [
  { id: "developer", label: "개발자" },
  { id: "team_manager", label: "팀 매니저" },
  { id: "auditor", label: "감사 담당" },
];

function previewFor(role: string): UIViewPreview {
  // A team manager here has the team dashboard and no usage screen, so the menu differs.
  const available = new Set(
    role === "team_manager" ? [...consoleIds.filter((id) => id !== "my.usage"), "team.home"] : consoleIds,
  );
  return {
    role,
    role_label: roles.find(({ id }) => id === role)?.label ?? role,
    scopes: role === "team_manager" ? ["chat:completion", "team:read"] : ["chat:completion"],
    allowed_features: [...available],
    migration_registry: bootstrapFeatures(available),
    default_entry: "/app/console",
    roles,
  };
}

const requests = vi.fn<(role: string | undefined) => void>();

function mockServer(): void {
  vi.spyOn(apiClient, "request").mockImplementation(((endpoint: unknown, options?: { query?: object }) => {
    // Health and the notice banner read here; neither matters to the mode.
    if (endpoint !== endpoints.uiBootstrap) return Promise.resolve({ status: "ok", rows: [], unread: 0 });
    const role = (options?.query as { view_as_role?: string } | undefined)?.view_as_role;
    requests(role);
    if (runtime.server === "refuse")
      return Promise.reject(new AppError("refused", { kind: "http", status: 400 }));
    return Promise.resolve(runtime.server === "old" || !role ? {} : { preview: previewFor(role) });
  }) as typeof apiClient.request);
}

function Path(): React.JSX.Element {
  return <output data-testid="path">{useLocation().pathname}</output>;
}

function renderShell(path: string): void {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const screenFor = (id: string, heading: string) => (
    <FeatureRoute feature={byId(id)}>
      <h1>{heading}</h1>
    </FeatureRoute>
  );
  render(
    <QueryClientProvider client={client}>
      <MemoryRouter initialEntries={[path]}>
        <Routes>
          <Route element={<AppShell />}>
            <Route index element={<DefaultEntryRedirect />} />
            <Route path="overview" element={screenFor("overview", "Overview content")} />
            <Route path="console" element={screenFor("my.dashboard", "Console content")} />
            <Route path="console/keys" element={screenFor("my.keys", "Keys content")} />
          </Route>
        </Routes>
        <Path />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

const sidebar = () => screen.getAllByRole("complementary", { name: "주 메뉴" })[0] as HTMLElement;
const modeBar = () => screen.queryByRole("region", { name: "사용자 모드" });

describe("view mode helpers", () => {
  it("belongs to the account that chose it and needs admin:read", () => {
    const admin = { id: "a", scopes: ["admin:read"] };
    expect(isUserModeActive({ viewMode: "user", viewModeAccount: "a" }, admin)).toBe(true);
    expect(isUserModeActive({ viewMode: "user", viewModeAccount: "b" }, admin)).toBe(false);
    expect(isUserModeActive({ viewMode: "admin", viewModeAccount: "a" }, admin)).toBe(false);
    expect(isUserModeActive({ viewMode: "user", viewModeAccount: "a" }, { id: "a", scopes: [] })).toBe(false);
    expect(isUserModeActive({ viewMode: "user", viewModeAccount: "" }, undefined)).toBe(false);
  });

  it("narrows the authority to the preview, or drops admin scopes without one", () => {
    runtime.scopes = [...adminScopes, "admin:write"];
    const real = baseAuth();
    const previewed = userModeAuth(real, previewFor("developer"));
    expect(previewed.user).toMatchObject({ id: "admin-1", role: "developer", scopes: ["chat:completion"] });
    expect(previewed.defaultEntry).toBe("/app/console");
    expect(previewed.capabilities.raw_prompt_view).toBe(false);
    expect(previewed.features.find((feature) => feature.featureId === "overview")?.serverAvailable).toBe(
      false,
    );
    expect(previewed.logout).toBe(real.logout);

    const fallback = userModeAuth(real, undefined);
    expect(fallback.user?.scopes).toEqual([
      "routing:read",
      "observability:read",
      "costs:read",
      "security:read",
    ]);
    expect(fallback.user?.role).toBe("admin");
    const overview = withoutAdminScopes(real.features).find((feature) => feature.featureId === "overview");
    expect(overview).toMatchObject({ serverAvailable: false, availabilityReason: "permission_denied" });
  });

  it("names built-in roles in the display language and keeps custom role names", () => {
    expect(viewRoleLabel("developer", "x", "ko")).toBe("개발자");
    expect(viewRoleLabel("developer", "x", "en")).toBe("Developer");
    expect(viewRoleLabel("auditor", "감사 담당", "en")).toBe("감사 담당");
    expect(viewRoleLabel("auditor", "", "ko")).toBe("auditor");
  });
});

describe("view mode preference", () => {
  beforeEach(() => {
    usePreferences.setState({ viewMode: "admin", viewAsRole: "developer", viewModeAccount: "" });
  });

  it("resets to admin mode when another account signs in", () => {
    const state = usePreferences.getState;
    state().enterUserMode("admin-1");
    state().setViewAsRole("team_manager");
    state().adoptViewModeAccount(undefined);
    state().adoptViewModeAccount("admin-1");
    expect(state()).toMatchObject({
      viewMode: "user",
      viewAsRole: "team_manager",
      viewModeAccount: "admin-1",
    });
    state().adoptViewModeAccount("admin-2");
    expect(state()).toMatchObject({ viewMode: "admin", viewAsRole: "developer", viewModeAccount: "" });
  });

  it("accepts only role identifiers and restores safe values from storage", async () => {
    usePreferences.getState().setViewAsRole("Developer <script>");
    expect(usePreferences.getState().viewAsRole).toBe("developer");
    localStorage.setItem(
      "vibe.app.preferences.v1",
      JSON.stringify({
        state: { viewMode: "user", viewModeAccount: "", viewAsRole: "bad role" },
        version: 0,
      }),
    );
    await usePreferences.persist.rehydrate();
    expect(usePreferences.getState()).toMatchObject({ viewMode: "admin", viewAsRole: "developer" });
    localStorage.setItem(
      "vibe.app.preferences.v1",
      JSON.stringify({
        state: { viewMode: "user", viewModeAccount: "admin-1", viewAsRole: "auditor" },
        version: 0,
      }),
    );
    await usePreferences.persist.rehydrate();
    expect(usePreferences.getState()).toMatchObject({
      viewMode: "user",
      viewModeAccount: "admin-1",
      viewAsRole: "auditor",
    });
    localStorage.removeItem("vibe.app.preferences.v1");
  });
});

describe("the shell in user mode", () => {
  beforeEach(() => {
    runtime.scopes = [...adminScopes];
    runtime.role = "admin";
    runtime.server = "preview";
    requests.mockClear();
    vi.restoreAllMocks();
    mockServer();
    usePreferences.setState({
      viewMode: "admin",
      viewAsRole: "developer",
      viewModeAccount: "",
      sidebarCollapsed: false,
      collapsedGroups: [],
      recentFeatures: [],
      favoriteFeatures: [],
      language: "ko",
    });
  });

  it("switches an administrator to the user console and back", async () => {
    const user = userEvent.setup();
    renderShell("/overview");
    expect(sidebar()).not.toHaveClass("console-sidebar");
    expect(modeBar()).toBeNull();

    await user.click(screen.getByRole("button", { name: "사용자 모드로 보기" }));
    expect(await screen.findByRole("heading", { name: "Console content" })).toBeVisible();
    expect(screen.getByTestId("path")).toHaveTextContent("/console");
    expect(sidebar()).toHaveClass("console-sidebar");
    const bar = modeBar() as HTMLElement;
    expect(bar).toHaveTextContent("사용자 모드로 보는 중");
    await waitFor(() => expect(requests).toHaveBeenCalledWith("developer"));
    expect(within(bar).getByRole("combobox", { name: "미리 볼 역할" })).toHaveValue("developer");
    expect(within(bar).getByText("사용자 모드로 보는 중").closest("strong")).toHaveAttribute(
      "title",
      "내 계정의 데이터로 보여 줍니다.",
    );
    // The account menu still names the account, not the previewed role.
    expect(document.querySelector(".user-card")).toHaveTextContent("역할: 관리자");

    await user.click(within(bar).getByRole("button", { name: "관리자 모드로 돌아가기" }));
    expect(modeBar()).toBeNull();
    expect(sidebar()).not.toHaveClass("console-sidebar");
    expect(screen.getByRole("heading", { name: "Console content" })).toBeVisible();
    expect(usePreferences.getState().viewMode).toBe("admin");
  });

  it("stays on a user console screen when switching from it", async () => {
    const user = userEvent.setup();
    renderShell("/console/keys");
    await user.click(screen.getByRole("button", { name: "사용자 모드로 보기" }));
    expect(await screen.findByRole("heading", { name: "Keys content" })).toBeVisible();
    expect(screen.getByTestId("path")).toHaveTextContent("/console/keys");
  });

  it("shows the gate instead of an administrator screen, and opens it in admin mode", async () => {
    usePreferences.setState({ viewMode: "user", viewModeAccount: "admin-1" });
    const user = userEvent.setup();
    renderShell("/overview");
    expect(
      await screen.findByRole("heading", { name: "사용자 모드에서는 볼 수 없는 화면입니다" }),
    ).toBeVisible();
    expect(screen.getByRole("alert")).toHaveTextContent("개발자 역할의 사용자는 이 화면을 열 수 없습니다");
    expect(screen.queryByRole("heading", { name: "Overview content" })).toBeNull();
    await user.click(screen.getByRole("button", { name: "관리자 모드로 전환" }));
    expect(screen.getByRole("heading", { name: "Overview content" })).toBeVisible();
    expect(screen.getByTestId("path")).toHaveTextContent("/overview");
  });

  it("changes the menu with the previewed role", async () => {
    usePreferences.setState({ viewMode: "user", viewModeAccount: "admin-1" });
    const user = userEvent.setup();
    renderShell("/console");
    expect(await within(sidebar()).findByRole("link", { name: "사용량" })).toBeVisible();
    await user.selectOptions(screen.getByRole("combobox", { name: "미리 볼 역할" }), "team_manager");
    await waitFor(() => expect(within(sidebar()).queryByRole("link", { name: "사용량" })).toBeNull());
    expect(requests).toHaveBeenCalledWith("team_manager");
    expect(usePreferences.getState().viewAsRole).toBe("team_manager");
    const options = within(screen.getByRole("combobox", { name: "미리 볼 역할" })).getAllByRole("option");
    expect(options.map((option) => option.textContent)).toEqual(["개발자", "팀 운영자", "감사 담당"]);
  });

  it("starts in admin mode for an account that did not choose user mode", () => {
    usePreferences.setState({ viewMode: "user", viewModeAccount: "someone-else" });
    renderShell("/overview");
    expect(modeBar()).toBeNull();
    expect(screen.getByRole("heading", { name: "Overview content" })).toBeVisible();
    expect(requests).not.toHaveBeenCalled();
  });

  it("offers the switch in the command palette and limits destinations to the role", async () => {
    usePreferences.setState({
      favoriteFeatures: ["overview", "my.keys"],
      recentFeatures: ["system.settings"],
    });
    const user = userEvent.setup();
    renderShell("/overview");
    await user.keyboard("{Control>}k{/Control}");
    await user.type(await screen.findByRole("combobox", { name: "메뉴 검색" }), "사용자 모드");
    await user.click(screen.getByRole("option", { name: /사용자 모드로 보기/ }));
    expect(await screen.findByRole("region", { name: "사용자 모드" })).toBeVisible();

    await user.keyboard("{Control>}k{/Control}");
    const list = await screen.findByRole("listbox");
    expect(within(list).queryByRole("option", { name: /^통합 현황/ })).toBeNull();
    expect(within(list).queryByRole("option", { name: /^시스템 설정/ })).toBeNull();
    expect(within(list).getByRole("option", { name: /^API 키/ })).toBeVisible();
    await user.type(screen.getByRole("combobox", { name: "메뉴 검색" }), "관리자 모드");
    await user.click(screen.getByRole("option", { name: /관리자 모드로 돌아가기/ }));
    expect(modeBar()).toBeNull();
  });

  it("offers nothing to a user without admin:read", async () => {
    runtime.scopes = ["chat:completion"];
    runtime.role = "developer";
    usePreferences.setState({ viewMode: "user", viewModeAccount: "admin-1" });
    const user = userEvent.setup();
    renderShell("/console");
    expect(screen.queryByRole("button", { name: "사용자 모드로 보기" })).toBeNull();
    expect(modeBar()).toBeNull();
    await user.keyboard("{Control>}k{/Control}");
    await user.type(await screen.findByRole("combobox", { name: "메뉴 검색" }), "사용자 모드");
    expect(screen.queryByRole("option", { name: /사용자 모드로 보기/ })).toBeNull();
    expect(requests).not.toHaveBeenCalled();
  });

  it("falls back to the administrator's own screens without admin ones on an older server", async () => {
    runtime.server = "old";
    usePreferences.setState({ viewMode: "user", viewModeAccount: "admin-1" });
    renderShell("/overview");
    expect(await screen.findByText("역할 미리보기는 v0.86.188부터")).toBeVisible();
    expect(screen.getByRole("combobox", { name: "미리 볼 역할" })).toBeDisabled();
    expect(screen.getByRole("heading", { name: "사용자 모드에서는 볼 수 없는 화면입니다" })).toBeVisible();
    expect(sidebar()).toHaveClass("console-sidebar");
  });

  it("explains a role the server refuses and keeps the way back", async () => {
    runtime.server = "refuse";
    usePreferences.setState({ viewMode: "user", viewModeAccount: "admin-1", viewAsRole: "deleted_role" });
    renderShell("/console");
    expect(await screen.findByText("이 역할은 미리 볼 수 없음")).toBeVisible();
    const select = screen.getByRole("combobox", { name: "미리 볼 역할" });
    expect(select).toHaveValue("deleted_role");
    expect(within(select).getByRole("option", { name: "개발자" })).toBeInTheDocument();
    expect(
      within(modeBar() as HTMLElement).getByRole("button", { name: "관리자 모드로 돌아가기" }),
    ).toBeVisible();
  });
});
