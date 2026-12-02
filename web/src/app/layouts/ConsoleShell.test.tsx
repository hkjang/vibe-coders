import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import axe from "axe-core";
import { MemoryRouter, Route, Routes } from "react-router";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { AppShell } from "@/app/layouts/AppShell";
import {
  arrangeConsoleNavigation,
  featureTitle,
  groupTitle,
  roleTitleEn,
  usesConsoleSidebar,
} from "@/app/layouts/console-navigation";
import type { NavigationItem } from "@/app/layouts/use-navigation-items";
import { migrationRegistry, type MigrationFeature } from "@/config/migration-registry";
import { apiClient } from "@/shared/api/client";
import { usePreferences } from "@/shared/stores/preferences";

const runtime = vi.hoisted(() => ({
  scopes: ["chat:completion"] as string[],
  role: "developer",
  backendVersion: "v0.86.187",
  name: "김개발" as string | undefined,
  hidden: [] as string[],
}));

vi.mock("@/app/auth/AuthProvider", async () => {
  const { testAuth } = await import("@/test/auth");
  return {
    useAuth: () => ({
      ...testAuth({
        role: runtime.role,
        scopes: runtime.scopes,
        backendVersion: runtime.backendVersion,
        user: { id: "usr_1", name: runtime.name, email: "dev@example.com", team_id: "platform" },
      }),
      features: migrationRegistry.filter((feature) => !runtime.hidden.includes(feature.featureId)),
    }),
  };
});

// The banner is another screen's component; the shell only decides whether to mount it.
vi.mock("@/features/console/notices/NoticeBanner", () => ({
  NoticeBanner: () => <div data-testid="notice-banner" />,
}));

function renderShell(route = "/console") {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={client}>
      <MemoryRouter initialEntries={[route]}>
        <Routes>
          <Route element={<AppShell />}>
            <Route path="console" element={<h1>Dashboard content</h1>} />
            <Route path="console/usage" element={<h1>Usage content</h1>} />
            <Route path="console/logs" element={<h1>Logs content</h1>} />
            <Route path="me" element={<h1>Home content</h1>} />
            <Route path="overview" element={<h1>Overview content</h1>} />
          </Route>
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

const sidebar = () => screen.getByRole("complementary");
const linkNames = (list: HTMLElement) =>
  within(list)
    .getAllByRole("link")
    .map((link) => link.textContent);

describe("user console shell", () => {
  beforeEach(() => {
    runtime.scopes = ["chat:completion"];
    runtime.role = "developer";
    runtime.backendVersion = "v0.86.187";
    runtime.name = "김개발";
    runtime.hidden = [];
    usePreferences.setState({
      theme: "light",
      language: "ko",
      density: "default",
      refreshInterval: 0,
      sidebarCollapsed: false,
      mobileSidebarOpen: false,
      collapsedGroups: [],
      recentFeatures: [],
      favoriteFeatures: [],
    });
    vi.spyOn(apiClient, "request").mockResolvedValue({ status: "ok" });
  });

  it("gives a user without admin:read the console sidebar in its order", async () => {
    const { container } = renderShell();
    const nav = within(sidebar());
    const lists = nav.getAllByRole("list");
    expect(linkNames(lists[0] as HTMLElement)).toEqual(["대시보드", "플레이그라운드", "API 키"]);
    expect(linkNames(nav.getByRole("list", { name: "분석" }))).toEqual(["사용량", "비용", "용량", "로그"]);
    expect(linkNames(nav.getByRole("list", { name: "관리" }))).toEqual(["지출 한도", "속도 제한"]);
    expect(linkNames(nav.getByRole("list", { name: "도움" }))).toEqual(["공지", "피드백", "문의하기"]);
    expect(nav.getByRole("link", { name: "문서" })).toHaveAttribute("href", "/console/docs");
    expect(nav.getByRole("link", { name: "대시보드" })).toHaveAttribute("aria-current", "page");
    expect(nav.getByRole("group", { name: "언어" })).toBeVisible();
    expect(nav.getByRole("group", { name: "테마" })).toBeVisible();
    // The user card: initial, name, role and team.
    const card = container.querySelector(".app-sidebar-desktop .console-user") as HTMLElement;
    expect(card).toHaveTextContent("김");
    expect(card).toHaveTextContent("김개발");
    expect(card).toHaveTextContent("개발자");
    expect(card).toHaveTextContent("팀 platform");
    // Nothing of the administrator sidebar: no favourites, no admin groups.
    expect(nav.queryByText("즐겨찾기")).not.toBeInTheDocument();
    expect(nav.queryByRole("link", { name: /통합 현황/ })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /즐겨찾기에 추가/ })).not.toBeInTheDocument();
    expect(await screen.findByTestId("notice-banner")).toBeInTheDocument();
    const result = await axe.run(container);
    expect(result.violations).toEqual([]);
  });

  it("keeps every other permitted screen under a closed 더 보기 group", async () => {
    renderShell();
    const nav = within(sidebar());
    const more = nav.getByRole("button", { name: "더 보기" });
    expect(more).toHaveAttribute("aria-expanded", "false");
    expect(nav.queryByRole("link", { name: "내 홈" })).not.toBeInTheDocument();
    await userEvent.click(more);
    expect(more).toHaveAttribute("aria-expanded", "true");
    const list = nav.getByRole("list", { name: "더 보기" });
    expect(within(list).getByRole("link", { name: "내 홈" })).toHaveAttribute("href", "/me");
    // No console screen is repeated there, and no admin-only screen appears.
    expect(linkNames(list)).not.toContain("사용량");
    expect(linkNames(list)).not.toContain("통합 현황");
  });

  it("opens 더 보기 by itself when the current screen lives there", () => {
    renderShell("/me");
    const nav = within(sidebar());
    expect(nav.getByRole("link", { name: "내 홈" })).toHaveAttribute("aria-current", "page");
  });

  it("does not render a console screen the user may not open", () => {
    runtime.hidden = ["my.cost", "my.playground", "my.docs"];
    renderShell();
    const nav = within(sidebar());
    expect(linkNames(nav.getByRole("list", { name: "분석" }))).toEqual(["사용량", "용량", "로그"]);
    expect(nav.queryByRole("link", { name: "플레이그라운드" })).not.toBeInTheDocument();
    expect(nav.queryByRole("link", { name: "문서" })).not.toBeInTheDocument();
  });

  it("folds a group away and back", async () => {
    renderShell();
    const nav = within(sidebar());
    const analytics = nav.getByRole("button", { name: "분석" });
    expect(analytics).toHaveAttribute("aria-expanded", "true");
    await userEvent.click(analytics);
    expect(nav.queryByRole("link", { name: "비용" })).not.toBeInTheDocument();
    expect(usePreferences.getState().collapsedGroups).toContain("console:analytics");
    await userEvent.click(analytics);
    expect(nav.getByRole("link", { name: "비용" })).toBeVisible();
  });

  it("links the breadcrumb root to the user's default entry", () => {
    renderShell("/console/usage");
    const breadcrumb = screen.getByRole("navigation", { name: "현재 위치" });
    // The configured entry (/app/overview) is not permitted; the console dashboard is.
    expect(within(breadcrumb).getByRole("link", { name: "Vibe Coders" })).toHaveAttribute("href", "/console");
    expect(within(breadcrumb).getByText("내 콘솔")).toBeVisible();
    expect(breadcrumb.querySelector("[aria-current=page]")).toHaveTextContent("사용량");
  });

  it("switches the shell to English and back", async () => {
    renderShell("/console/usage");
    const nav = within(sidebar());
    await userEvent.click(
      within(nav.getByRole("group", { name: "언어" })).getByRole("button", { name: "English" }),
    );
    expect(usePreferences.getState().language).toBe("en");
    expect(document.documentElement.lang).toBe("en");
    expect(linkNames(nav.getByRole("list", { name: "Analytics" }))).toEqual([
      "Usage",
      "Cost",
      "Capacity",
      "Logs",
    ]);
    expect(nav.getByRole("link", { name: "Spend limits" })).toBeVisible();
    expect(nav.getByRole("button", { name: "More" })).toBeVisible();
    const breadcrumb = screen.getByRole("navigation", { name: "Breadcrumb" });
    expect(within(breadcrumb).getByText("My console")).toBeVisible();
    expect(breadcrumb.querySelector("[aria-current=page]")).toHaveTextContent("Usage");
    expect(document.querySelector(".app-sidebar-desktop .console-user")).toHaveTextContent("Developer");
    await userEvent.click(
      within(nav.getByRole("group", { name: "Language" })).getByRole("button", { name: "한국어" }),
    );
    expect(document.documentElement.lang).toBe("ko");
    expect(nav.getByRole("link", { name: "사용량" })).toBeVisible();
  });

  it("switches the theme and reflects a system preference", async () => {
    renderShell();
    const theme = within(sidebar()).getByRole("group", { name: "테마" });
    expect(within(theme).getByRole("button", { name: "밝게" })).toHaveAttribute("aria-pressed", "true");
    await userEvent.click(within(theme).getByRole("button", { name: "어둡게" }));
    expect(usePreferences.getState().theme).toBe("dark");
    expect(within(theme).getByRole("button", { name: "어둡게" })).toHaveAttribute("aria-pressed", "true");
  });

  it("keeps language and theme reachable in the icon-only sidebar", async () => {
    usePreferences.setState({ sidebarCollapsed: true });
    renderShell();
    const nav = within(sidebar());
    expect(sidebar()).toHaveAttribute("data-collapsed", "true");
    expect(nav.getByRole("link", { name: "사용량" })).toHaveAttribute("title", "사용량");
    await userEvent.click(nav.getByRole("button", { name: /^언어: 한국어/ }));
    expect(usePreferences.getState().language).toBe("en");
    await userEvent.click(nav.getByRole("button", { name: /^Theme: light/ }));
    expect(usePreferences.getState().theme).toBe("dark");
    await userEvent.click(nav.getByRole("button", { name: "Expand sidebar" }));
    expect(usePreferences.getState().sidebarCollapsed).toBe(false);
    usePreferences.setState({ language: "ko" });
  });

  it("offers the language in the display settings menu", async () => {
    renderShell();
    await userEvent.click(screen.getByLabelText("화면 표시 설정"));
    await userEvent.selectOptions(screen.getByRole("combobox", { name: "언어" }), "en");
    expect(usePreferences.getState().language).toBe("en");
    expect(screen.getByLabelText("Display settings")).toBeVisible();
  });

  it("greets a nameless user by the local part of their e-mail in the user card", () => {
    runtime.name = "";
    renderShell();
    expect(document.querySelector(".app-sidebar-desktop .console-user")).toHaveTextContent("dev");
  });

  it("keeps the administrator sidebar for admin:read, with the console as the 내 콘솔 group", async () => {
    runtime.scopes = ["admin:read", "chat:completion"];
    runtime.role = "admin";
    renderShell("/overview");
    const nav = within(sidebar());
    expect(nav.getByText("즐겨찾기")).toBeVisible();
    expect(nav.getByRole("link", { name: /^통합 현황/ })).toBeVisible();
    expect(nav.getByRole("button", { name: "내 콘솔" })).toHaveAttribute("aria-expanded", "true");
    expect(nav.getByRole("link", { name: /^사용량/ })).toHaveAttribute("href", "/console/usage");
    expect(nav.queryByRole("group", { name: "언어" })).not.toBeInTheDocument();
    expect(document.querySelector(".console-sidebar")).toBeNull();
    // The administrator's root stays the overview.
    const breadcrumb = screen.getByRole("navigation", { name: "현재 위치" });
    expect(within(breadcrumb).getByRole("link", { name: "Vibe Coders" })).toHaveAttribute(
      "href",
      "/overview",
    );
    // English names apply to the console screens only; the rest stays Korean.
    await userEvent.click(screen.getByLabelText("화면 표시 설정"));
    await userEvent.selectOptions(screen.getByRole("combobox", { name: "언어" }), "en");
    expect(nav.getByRole("button", { name: "My console" })).toBeVisible();
    expect(nav.getByRole("link", { name: /^Usage/ })).toBeVisible();
    expect(nav.getByRole("link", { name: /^통합 현황/ })).toBeVisible();
  });

  it("keeps the previous sidebar on a server without console screens", () => {
    runtime.backendVersion = "v0.86.100";
    renderShell("/me");
    expect(document.querySelector(".console-sidebar")).toBeNull();
    expect(within(sidebar()).getByText("즐겨찾기")).toBeVisible();
    expect(screen.queryByTestId("notice-banner")).not.toBeInTheDocument();
  });
});

describe("console navigation model", () => {
  const item = (featureId: string, title = featureId): NavigationItem =>
    ({
      feature: { featureId, title, group: "g" } as MigrationFeature,
      effective: { permitted: true, status: "preview", readOnly: false },
    }) as NavigationItem;

  it("arranges permitted screens and leaves the rest for 더 보기", () => {
    const arranged = arrangeConsoleNavigation([
      item("team.portal"),
      item("my.logs"),
      item("my.docs"),
      item("my.dashboard"),
      item("my.usage"),
      item("my.notices"),
      item("me.home"),
    ]);
    expect(arranged.primary.map(({ feature }) => feature.featureId)).toEqual(["my.dashboard"]);
    expect(arranged.analytics.map(({ feature }) => feature.featureId)).toEqual(["my.usage", "my.logs"]);
    expect(arranged.manage).toEqual([]);
    expect(arranged.support.map(({ feature }) => feature.featureId)).toEqual(["my.notices"]);
    expect(arranged.docs?.feature.featureId).toBe("my.docs");
    expect(arranged.more.map(({ feature }) => feature.featureId)).toEqual(["team.portal", "me.home"]);
  });

  it("chooses the console sidebar only for a signed-in user without admin:read who has console screens", () => {
    const items = [item("my.dashboard"), item("me.home")];
    expect(usesConsoleSidebar({ scopes: ["chat:completion"] }, items)).toBe(true);
    expect(usesConsoleSidebar({ scopes: ["admin:read"] }, items)).toBe(false);
    expect(usesConsoleSidebar(undefined, items)).toBe(false);
    expect(usesConsoleSidebar({ scopes: [] }, [item("me.home")])).toBe(false);
  });

  it("names console screens in English and leaves the others as registered", () => {
    expect(featureTitle({ featureId: "my.spend_limits", title: "지출 한도" }, "en")).toBe("Spend limits");
    expect(featureTitle({ featureId: "my.spend_limits", title: "지출 한도" }, "ko")).toBe("지출 한도");
    expect(featureTitle({ featureId: "overview", title: "통합 현황" }, "en")).toBe("통합 현황");
    expect(groupTitle("내 콘솔", "en")).toBe("My console");
    expect(groupTitle("개요", "en")).toBe("개요");
    expect(roleTitleEn("developer")).toBe("Developer");
    expect(roleTitleEn("data_steward")).toBe("Data steward");
    expect(roleTitleEn(undefined)).toBe("Unknown");
  });

  it("has an English name for every console screen of the registry", () => {
    for (const feature of migrationRegistry.filter((entry) => entry.featureId.startsWith("my."))) {
      expect(featureTitle(feature, "en"), feature.featureId).not.toBe(feature.title);
    }
  });
});
