import { LegacyLink } from "@/shared/components/ui/LegacyLink";
import "./navigation.css";

import { useQuery } from "@tanstack/react-query";
import { Eye, EyeOff, ExternalLink, Menu, MonitorCog, Search, Star } from "lucide-react";
import { lazy, Suspense, useEffect, useRef, useState } from "react";
import { Link, Outlet, useLocation } from "react-router";

import { useAuth } from "@/app/auth/AuthProvider";
import { AppVersionNotice } from "@/app/layouts/AppVersionNotice";
import { CommandPalette } from "@/app/layouts/CommandPalette";
import { ConsoleSidebar } from "@/app/layouts/ConsoleSidebar";
import { featureTitle, groupTitle, usesConsoleSidebar } from "@/app/layouts/console-navigation";
import { ShortcutSheet } from "@/app/layouts/ShortcutSheet";
import { Sidebar } from "@/app/layouts/Sidebar";
import { HeaderMenu } from "@/app/layouts/HeaderMenu";
import { RecentScreens } from "@/app/layouts/RecentScreens";
import { navigationLabels } from "@/app/layouts/navigation-labels";
import { useNavigationItems } from "@/app/layouts/use-navigation-items";
import { resolveDefaultEntry } from "@/app/router/default-entry";
import { UserModeBar } from "@/app/view-mode/UserModeBar";
import { useViewMode, useViewModeToggle } from "@/app/view-mode/view-mode";
import { ViewModeProvider } from "@/app/view-mode/ViewModeProvider";
import { featureByPath } from "@/config/migration-registry";
import { healthStatusLabels, preferenceLabels, roleLabel, uiLabels } from "@/config/ui-labels";
import { apiClient } from "@/shared/api/client";
import { endpoints } from "@/shared/api/endpoints";
import { Badge } from "@/shared/components/ui/Badge";
import { Button } from "@/shared/components/ui/Button";
import { GuideLinks } from "@/shared/guides/GuideLinks";
import { useReturnFocus } from "@/shared/hooks/use-return-focus";
import { useDocumentLanguage, useLanguage, useT } from "@/shared/i18n";
import { canOpenLegacyAdmin } from "@/shared/permissions/legacy-admin";
import { FeatureTelemetry } from "@/shared/telemetry/FeatureTelemetry";
import {
  usePreferences,
  type DensityPreference,
  type LanguagePreference,
  type RefreshInterval,
  type ThemePreference,
} from "@/shared/stores/preferences";

const refreshValues = new Set([0, 60, 300]);
const FavoritesDialog = lazy(() => import("./FavoritesDialog"));
const SessionPermissionsDialog = lazy(() => import("./SessionPermissionsDialog"));
// The pinned notice of the user console. It loads after the shell, and only when the
// server offers notices, so an older server is never asked for them.
const NoticeBanner = lazy(() =>
  import("@/features/console/notices/NoticeBanner").then((module) => ({ default: module.NoticeBanner })),
);

function shortcutReturnTarget(): HTMLElement | null {
  const active = document.activeElement;
  if (!(active instanceof HTMLElement)) return null;
  // A keyboard-opened overlay closes the header disclosure. Return to its
  // visible summary, rather than an input or action that has become hidden.
  return active.closest("details[name='console-header-menu']")?.querySelector("summary") ?? active;
}

/** The shell, inside the administrator's view mode (user mode narrows what it shows). */
export function AppShell(): React.JSX.Element {
  return (
    <ViewModeProvider>
      <AppShellFrame />
    </ViewModeProvider>
  );
}

function AppShellFrame(): React.JSX.Element {
  const auth = useAuth();
  const viewMode = useViewMode();
  const toggleViewMode = useViewModeToggle();
  // The account itself, not the role it is being viewed as.
  const accountUser = viewMode.realUser ?? auth.user;
  const location = useLocation();
  const t = useT();
  const language = useLanguage();
  const setLanguage = usePreferences((state) => state.setLanguage);
  useDocumentLanguage();
  const [paletteOpen, setPaletteOpen] = useState(false);
  const [shortcutsOpen, setShortcutsOpen] = useState(false);
  const [favoritesOpen, setFavoritesOpen] = useState(false);
  const [permissionsOpen, setPermissionsOpen] = useState(false);
  const permissionsReturnFocusRef = useRef<HTMLElement | null>(null);
  const favoritesReturnFocusRef = useRef<HTMLElement | null>(null);
  const userMenuRef = useRef<HTMLDetailsElement>(null);
  const mobileMenuTriggerRef = useRef<HTMLButtonElement>(null);
  const { returnFocusRef: paletteReturnFocusRef, remember: rememberPalette } = useReturnFocus();
  const { returnFocusRef: shortcutReturnFocusRef, remember: rememberShortcut } = useReturnFocus();
  const theme = usePreferences((state) => state.theme);
  const density = usePreferences((state) => state.density);
  const refreshInterval = usePreferences((state) => state.refreshInterval);
  const setTheme = usePreferences((state) => state.setTheme);
  const setDensity = usePreferences((state) => state.setDensity);
  const setRefreshInterval = usePreferences((state) => state.setRefreshInterval);
  const setMobileSidebarOpen = usePreferences((state) => state.setMobileSidebarOpen);
  const currentFeature = featureByPath(location.pathname, auth.features);
  const available = useNavigationItems();
  const currentNavigationItem = available.find(
    ({ feature }) => feature.featureId === currentFeature?.featureId,
  );
  const currentNavigationId = currentNavigationItem?.feature.featureId;
  const favoriteFeatures = usePreferences((state) => state.favoriteFeatures);
  const toggleFavorite = usePreferences((state) => state.toggleFavorite);
  const isFavorite = Boolean(currentFeature && favoriteFeatures.includes(currentFeature.featureId));
  const showBreadcrumbGroup = currentFeature && currentFeature.group !== currentFeature.title;
  const showLegacyAdmin = canOpenLegacyAdmin(auth);
  // A user without admin:read gets the user console sidebar and lands on their console.
  const consoleShell = usesConsoleSidebar(auth.user, available);
  const showNotices = available.some(({ feature }) => feature.featureId === "my.notices");
  const homePath = resolveDefaultEntry(auth.defaultEntry, {
    features: auth.features,
    user: auth.user,
    backendVersion: auth.backendVersion,
    legacyFallback: auth.legacyFallback,
  });
  const currentTitle = currentFeature ? featureTitle(currentFeature, language) : undefined;

  const health = useQuery({
    queryKey: ["gateway", "health"],
    queryFn: ({ signal }) => apiClient.request(endpoints.health, { signal, routeId: "shell" }),
    staleTime: 10_000,
    refetchInterval: refreshInterval ? refreshInterval * 1_000 : false,
    refetchIntervalInBackground: false,
  });
  const healthState = health.isError
    ? health.data
      ? "degraded"
      : "disconnected"
    : health.data?.status === "ok"
      ? "healthy"
      : "checking";
  const healthLabelsEn = {
    healthy: "Healthy",
    degraded: "Degraded",
    disconnected: "Disconnected",
    checking: "Checking",
  } as const;
  const healthLabel = language === "en" ? healthLabelsEn[healthState] : healthStatusLabels[healthState];
  const healthTone =
    healthState === "healthy"
      ? "success"
      : healthState === "degraded"
        ? "warning"
        : healthState === "disconnected"
          ? "danger"
          : "muted";

  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent): void => {
      if (event.isComposing || event.keyCode === 229) return;
      if ((event.metaKey || event.ctrlKey) && event.key.toLocaleLowerCase() === "k") {
        event.preventDefault();
        if (!paletteOpen) rememberPalette(shortcutReturnTarget());
        setPaletteOpen(true);
        return;
      }
      // "?" only opens help when the operator is not typing into something.
      if (event.key !== "?" || event.metaKey || event.ctrlKey || event.altKey) return;
      const target = event.target;
      if (target instanceof HTMLElement) {
        if (target.isContentEditable) return;
        const tag = target.tagName;
        if (tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT") return;
      }
      event.preventDefault();
      if (!shortcutsOpen) rememberShortcut(shortcutReturnTarget());
      setShortcutsOpen(true);
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [paletteOpen, shortcutsOpen, rememberPalette, rememberShortcut]);

  // The palette offers recently opened screens; this is where "recent" is recorded.
  const rememberFeature = usePreferences((state) => state.rememberFeature);
  useEffect(() => {
    if (currentNavigationId) rememberFeature(currentNavigationId);
  }, [currentNavigationId, rememberFeature]);

  return (
    <FeatureTelemetry feature={currentFeature}>
      <div className="app-frame" inert={paletteOpen} aria-hidden={paletteOpen || undefined}>
        <a className="skip-link" href="#main-content">
          {t("본문으로 건너뛰기", "Skip to content")}
        </a>
        {consoleShell ? (
          <ConsoleSidebar mobileTriggerRef={mobileMenuTriggerRef} />
        ) : (
          <Sidebar
            mobileTriggerRef={mobileMenuTriggerRef}
            onManageFavorites={(trigger, mobile) => {
              favoritesReturnFocusRef.current = mobile ? mobileMenuTriggerRef.current : trigger;
              if (mobile) setMobileSidebarOpen(false);
              setFavoritesOpen(true);
            }}
          />
        )}
        <div className="app-column" data-view-mode={viewMode.active ? "user" : undefined}>
          <UserModeBar />
          <header className="app-header">
            <Button
              ref={mobileMenuTriggerRef}
              className="mobile-menu-button"
              size="icon"
              variant="ghost"
              onClick={() => setMobileSidebarOpen(true)}
              aria-label={t("탐색 메뉴 열기", "Open navigation")}
            >
              <Menu aria-hidden="true" />
            </Button>
            <nav className="breadcrumb" aria-label={t("현재 위치", "Breadcrumb")}>
              <Link to={homePath}>Vibe Coders</Link>
              <span aria-hidden="true">/</span>
              {showBreadcrumbGroup ? (
                <>
                  <span>{groupTitle(currentFeature.group, language)}</span>
                  <span aria-hidden="true">/</span>
                </>
              ) : null}
              {currentFeature ? (
                <strong aria-current="page">{currentTitle}</strong>
              ) : (
                <strong aria-current="page">{uiLabels.console}</strong>
              )}
            </nav>

            {currentNavigationItem && !consoleShell ? (
              <Button
                className="header-favorite"
                size="icon"
                variant="ghost"
                aria-label={
                  isFavorite
                    ? navigationLabels.remove(currentNavigationItem.feature.title)
                    : navigationLabels.add(currentNavigationItem.feature.title)
                }
                title={
                  isFavorite
                    ? navigationLabels.remove(currentNavigationItem.feature.title)
                    : navigationLabels.add(currentNavigationItem.feature.title)
                }
                aria-pressed={isFavorite}
                onClick={() => toggleFavorite(currentNavigationItem.feature.featureId)}
              >
                <Star aria-hidden="true" fill={isFavorite ? "currentColor" : "none"} />
              </Button>
            ) : null}

            <button
              className="header-search"
              onClick={(event) => {
                rememberPalette(event);
                setPaletteOpen(true);
              }}
              aria-label={t("명령 팔레트 열기", "Open command palette")}
            >
              <Search aria-hidden="true" />
              <span>{t("검색", "Search")}</span>
              <kbd>⌘K</kbd>
            </button>

            <div className="header-controls">
              {viewMode.available ? (
                <Button
                  className="header-view-mode"
                  size="small"
                  variant={viewMode.active ? "primary" : "secondary"}
                  onClick={toggleViewMode}
                  aria-label={
                    viewMode.active
                      ? t("관리자 모드로 돌아가기", "Back to admin mode")
                      : t("사용자 모드로 보기", "View as a user")
                  }
                  title={
                    viewMode.active
                      ? t("관리자 모드로 돌아가기", "Back to admin mode")
                      : t(
                          "사용자 모드로 보기 — 내 계정의 데이터로 사용자 화면을 봅니다",
                          "View as a user — user screens with your own account's data",
                        )
                  }
                >
                  {viewMode.active ? <EyeOff aria-hidden="true" /> : <Eye aria-hidden="true" />}
                  <span>
                    {viewMode.active
                      ? t("관리자 모드", "Admin mode")
                      : t("사용자 모드로 보기", "View as user")}
                  </span>
                </Button>
              ) : null}
              <Badge tone={healthTone}>
                <span className="status-dot" aria-hidden="true" />
                {healthLabel}
              </Badge>
              <label className="compact-select">
                <span className="sr-only">{t("자동 새로고침 간격", "Auto-refresh interval")}</span>
                <select
                  value={refreshInterval}
                  onChange={(event) => {
                    const value = Number(event.target.value);
                    if (refreshValues.has(value)) setRefreshInterval(value as RefreshInterval);
                  }}
                >
                  <option value={0}>{t("자동 갱신 끔", "Auto-refresh off")}</option>
                  <option value={60}>{t("1분", "1 min")}</option>
                  <option value={300}>{t("5분", "5 min")}</option>
                </select>
              </label>
              <HeaderMenu
                className="preference-menu"
                label={t("화면 표시 설정", "Display settings")}
                icon={<MonitorCog aria-hidden="true" />}
              >
                <div className="popover-card">
                  <label>
                    {preferenceLabels.theme}
                    <select
                      value={theme}
                      onChange={(event) => setTheme(event.target.value as ThemePreference)}
                    >
                      <option value="light">{preferenceLabels.light}</option>
                      <option value="dark">{preferenceLabels.dark}</option>
                      <option value="system">{preferenceLabels.system}</option>
                    </select>
                  </label>
                  <label>
                    {preferenceLabels.density}
                    <select
                      value={density}
                      onChange={(event) => setDensity(event.target.value as DensityPreference)}
                    >
                      <option value="compact">{preferenceLabels.compact}</option>
                      <option value="default">{preferenceLabels.default}</option>
                      <option value="comfortable">{preferenceLabels.comfortable}</option>
                    </select>
                  </label>
                  <label>
                    자동 갱신 주기
                    <select
                      value={refreshInterval}
                      onChange={(event) => {
                        const value = Number(event.target.value);
                        if (refreshValues.has(value)) setRefreshInterval(value as RefreshInterval);
                      }}
                    >
                      <option value={0}>{t("자동 갱신 끔", "Auto-refresh off")}</option>
                      <option value={60}>{t("1분", "1 min")}</option>
                      <option value={300}>{t("5분", "5 min")}</option>
                    </select>
                  </label>
                  <label>
                    {t("언어", "Language")}
                    <select
                      value={language}
                      onChange={(event) => setLanguage(event.target.value as LanguagePreference)}
                    >
                      <option value="ko">한국어</option>
                      <option value="en">English</option>
                    </select>
                  </label>
                </div>
              </HeaderMenu>
              {showLegacyAdmin ? (
                <LegacyLink className="header-legacy" href="/admin">
                  {t("기존 화면", "Classic console")} <ExternalLink aria-hidden="true" />
                </LegacyLink>
              ) : null}
              <HeaderMenu
                className="user-menu"
                menuRef={userMenuRef}
                label={t("사용자 메뉴", "User menu")}
                icon={
                  <span className="avatar" aria-hidden="true">
                    {(accountUser?.name ?? accountUser?.email ?? "A").slice(0, 1).toUpperCase()}
                  </span>
                }
              >
                <div className="popover-card user-card">
                  <strong>{accountUser?.name ?? accountUser?.email ?? uiLabels.legacyAdministrator}</strong>
                  <span>역할: {roleLabel(accountUser?.role)}</span>
                  <span>팀: {accountUser?.team_id || "-"}</span>
                  <span>백엔드 {auth.backendVersion}</span>
                  <span>UI {auth.uiVersion}</span>
                  <span>API {auth.apiVersion}</span>
                  <Button
                    variant="secondary"
                    onClick={() => {
                      permissionsReturnFocusRef.current =
                        userMenuRef.current?.querySelector("summary") ?? null;
                      if (userMenuRef.current) userMenuRef.current.open = false;
                      setPermissionsOpen(true);
                    }}
                  >
                    {t("내 권한 확인", "My permissions")}
                  </Button>
                  <GuideLinks
                    compact
                    includeAdmin={!accountUser || accountUser.scopes.includes("admin:read")}
                  />
                  <RecentScreens
                    onNavigate={() => {
                      if (userMenuRef.current) userMenuRef.current.open = false;
                      requestAnimationFrame(() => document.getElementById("main-content")?.focus());
                    }}
                  />
                  {showLegacyAdmin ? (
                    <LegacyLink className="button button-secondary button-default" href="/admin">
                      {uiLabels.legacyAdmin} 열기 <ExternalLink aria-hidden="true" />
                    </LegacyLink>
                  ) : null}
                  <Button variant="secondary" onClick={() => void auth.logout()}>
                    {t("로그아웃", "Sign out")}
                  </Button>
                </div>
              </HeaderMenu>
            </div>
          </header>
          <main className="app-main" id="main-content" tabIndex={-1}>
            {showNotices ? (
              <Suspense fallback={null}>
                <NoticeBanner />
              </Suspense>
            ) : null}
            <AppVersionNotice />
            <Outlet />
          </main>
        </div>
        <CommandPalette
          open={paletteOpen}
          onOpenChange={setPaletteOpen}
          returnFocusRef={paletteReturnFocusRef}
          onShowShortcuts={() => {
            rememberShortcut(paletteReturnFocusRef.current);
            setShortcutsOpen(true);
          }}
        />
        <ShortcutSheet
          open={shortcutsOpen}
          onOpenChange={setShortcutsOpen}
          returnFocusRef={shortcutReturnFocusRef}
        />
        {permissionsOpen ? (
          <Suspense
            fallback={
              <span role="status" className="sr-only">
                권한 정보를 준비하고 있습니다.
              </span>
            }
          >
            <SessionPermissionsDialog
              onClose={() => setPermissionsOpen(false)}
              returnFocusRef={permissionsReturnFocusRef}
            />
          </Suspense>
        ) : null}
        {favoritesOpen ? (
          <Suspense
            fallback={
              <span role="status" className="sr-only">
                즐겨찾기를 준비하고 있습니다.
              </span>
            }
          >
            <FavoritesDialog
              onClose={() => setFavoritesOpen(false)}
              returnFocusRef={favoritesReturnFocusRef}
            />
          </Suspense>
        ) : null}
      </div>
    </FeatureTelemetry>
  );
}
