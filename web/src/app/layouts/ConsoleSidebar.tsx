import * as Dialog from "@radix-ui/react-dialog";
import { useEffect, useSyncExternalStore, type RefObject } from "react";
import { NavLink, useLocation } from "react-router";

import { useAuth } from "@/app/auth/AuthProvider";
import { featureByPath, featurePath } from "@/config/migration-registry";
import { roleLabel } from "@/config/ui-labels";
import { SegmentedControl } from "@/shared/components/ui/SegmentedControl";
import { useLanguage, useT } from "@/shared/i18n";
import { usePreferences, type LanguagePreference } from "@/shared/stores/preferences";

import { ConsoleIcon, type ConsoleIconName } from "./console-icons";
import { arrangeConsoleNavigation, consoleIcon, featureTitle, roleTitleEn } from "./console-navigation";
import { SidebarNavigation } from "./SidebarNavigation";
import { useNavigationItems, type NavigationItem } from "./use-navigation-items";
import "./console-sidebar.css";

// Keys of the collapsible groups in the persisted `collapsedGroups` preference.
// "더 보기" starts closed, so the preference records that it was opened.
const analyticsGroup = "console:analytics";
const manageGroup = "console:manage";
const moreOpenGroup = "console:more:open";

const darkQuery = "(prefers-color-scheme: dark)";
function subscribeSystemTheme(notify: () => void): () => void {
  const query = window.matchMedia(darkQuery);
  query.addEventListener("change", notify);
  return () => query.removeEventListener("change", notify);
}

/** The theme on screen: the chosen one, or the system's while the preference is `system`. */
function useResolvedTheme(): "light" | "dark" {
  const theme = usePreferences((state) => state.theme);
  const systemDark = useSyncExternalStore(
    subscribeSystemTheme,
    () => window.matchMedia(darkQuery).matches,
    () => false,
  );
  return theme === "system" ? (systemDark ? "dark" : "light") : theme;
}

interface ConsoleSidebarProps {
  mobileTriggerRef: RefObject<HTMLButtonElement | null>;
}

/**
 * The sidebar of a user without `admin:read`: their own console first, grouped the
 * way they use it, with language, theme and their identity at the bottom. Items come
 * from the same permitted-feature list as the administrator sidebar, so a screen the
 * user may not open is never drawn, and every other screen they may open stays
 * reachable under "더 보기".
 */
export function ConsoleSidebar({ mobileTriggerRef }: ConsoleSidebarProps): React.JSX.Element {
  const t = useT();
  const language = useLanguage();
  const auth = useAuth();
  const { pathname } = useLocation();
  const collapsed = usePreferences((state) => state.sidebarCollapsed);
  const mobileOpen = usePreferences((state) => state.mobileSidebarOpen);
  const collapsedGroups = usePreferences((state) => state.collapsedGroups);
  const toggleSidebar = usePreferences((state) => state.toggleSidebar);
  const setMobileOpen = usePreferences((state) => state.setMobileSidebarOpen);
  const toggleGroup = usePreferences((state) => state.toggleGroup);
  const setLanguage = usePreferences((state) => state.setLanguage);
  const setTheme = usePreferences((state) => state.setTheme);
  const theme = useResolvedTheme();
  const available = useNavigationItems();
  const navigation = arrangeConsoleNavigation(available);
  const menuSignature = JSON.stringify([
    language,
    collapsedGroups,
    available.map(({ feature, effective }) => [feature.featureId, effective.status]),
  ]);
  const currentId = featureByPath(pathname, auth.features)?.featureId;
  // The group that holds the open screen is shown even if it was folded away.
  const holdsCurrent = (items: readonly NavigationItem[]): boolean =>
    items.some(({ feature }) => feature.featureId === currentId);

  useEffect(() => {
    const query = window.matchMedia("(max-width: 63.9375rem)");
    const closeOnDesktop = (event: MediaQueryListEvent): void => {
      if (!event.matches) setMobileOpen(false);
    };
    query.addEventListener("change", closeOnDesktop);
    return () => query.removeEventListener("change", closeOnDesktop);
  }, [setMobileOpen]);

  const userName = auth.user?.name || auth.user?.email?.split("@", 1)[0] || t("사용자", "User");
  const role = language === "en" ? roleTitleEn(auth.user?.role) : roleLabel(auth.user?.role);
  const team = auth.user?.team_id;

  const content = (mobile: boolean): React.JSX.Element => {
    const compact = !mobile && collapsed;
    const item = ({ feature }: NavigationItem): React.JSX.Element => {
      const label = featureTitle(feature, language);
      const icon = consoleIcon(feature.featureId);
      return (
        <li key={feature.featureId}>
          <NavLink
            to={featurePath(feature)}
            end={feature.featureId === "my.dashboard"}
            aria-label={label}
            title={compact ? label : undefined}
            onClick={() => {
              if (mobile) setMobileOpen(false);
            }}
          >
            <span className="console-nav-icon" aria-hidden="true">
              {icon ? (
                <ConsoleIcon name={icon} />
              ) : (
                <span className="console-nav-letter">{label.slice(0, 1)}</span>
              )}
            </span>
            <span className="nav-copy">{label}</span>
          </NavLink>
        </li>
      );
    };
    const group = (
      id: string,
      label: string,
      items: readonly NavigationItem[],
      open: boolean,
      icon?: ConsoleIconName,
    ): React.JSX.Element | null => {
      if (items.length === 0) return null;
      // Icon-only mode has no room for a heading: named groups become a divider with
      // their items always shown; "더 보기" keeps a toggle because it starts closed.
      const expanded = open || holdsCurrent(items) || (compact && !icon);
      return (
        <>
          {compact && !icon ? (
            <div className="console-nav-divider" role="presentation" />
          ) : (
            <button
              type="button"
              className="console-nav-group"
              onClick={() => toggleGroup(id)}
              aria-expanded={expanded}
              aria-label={compact ? label : undefined}
              title={compact ? label : undefined}
            >
              {compact && icon ? (
                <span className="console-nav-icon" aria-hidden="true">
                  <ConsoleIcon name={icon} />
                </span>
              ) : (
                <>
                  <span>{label}</span>
                  <span className="console-nav-chevron" data-open={expanded} aria-hidden="true">
                    <ConsoleIcon name="chevron" />
                  </span>
                </>
              )}
            </button>
          )}
          {expanded ? <ul aria-label={label}>{items.map(item)}</ul> : null}
        </>
      );
    };
    const languageOptions = [
      { value: "ko" as const, label: "KO", ariaLabel: "한국어" },
      { value: "en" as const, label: "EN", ariaLabel: "English" },
    ];
    return (
      <>
        {mobile ? (
          <>
            <Dialog.Title className="sr-only">{t("주 메뉴", "Main menu")}</Dialog.Title>
            <Dialog.Description className="sr-only">
              {t("내 콘솔 화면으로 이동합니다.", "Go to a screen of your console.")}
            </Dialog.Description>
          </>
        ) : null}
        <div className="sidebar-brand">
          <span className="brand-mark" aria-hidden="true">
            V
          </span>
          <span className="sidebar-brand-copy">
            <strong>Vibe Coders</strong>
            <small>{t("콘솔", "Console")}</small>
          </span>
          {mobile ? (
            <Dialog.Close asChild>
              <button
                type="button"
                className="console-icon-button sidebar-mobile-close"
                aria-label={t("탐색 메뉴 닫기", "Close navigation")}
              >
                <ConsoleIcon name="close" />
              </button>
            </Dialog.Close>
          ) : null}
        </div>

        <SidebarNavigation mobile={mobile} collapsed={compact} menuSignature={menuSignature}>
          <div className="console-nav-main">
            {navigation.primary.length > 0 ? <ul>{navigation.primary.map(item)}</ul> : null}
            {group(
              analyticsGroup,
              t("분석", "Analytics"),
              navigation.analytics,
              !collapsedGroups.includes(analyticsGroup),
            )}
            {group(
              manageGroup,
              t("관리", "Manage"),
              navigation.manage,
              !collapsedGroups.includes(manageGroup),
            )}
            {group(
              moreOpenGroup,
              t("더 보기", "More"),
              navigation.more,
              collapsedGroups.includes(moreOpenGroup),
              "more",
            )}
          </div>

          <div className="console-nav-footer">
            {navigation.support.length > 0 ? (
              <ul aria-label={t("도움", "Help")}>{navigation.support.map(item)}</ul>
            ) : null}
            {compact ? (
              <>
                <button
                  type="button"
                  className="console-nav-toggle"
                  onClick={() => setLanguage(language === "ko" ? "en" : "ko")}
                  aria-label={t("언어: 한국어. English로 바꾸기", "Language: English. Switch to 한국어")}
                  title={t("언어: 한국어", "Language: English")}
                >
                  <span className="console-nav-language">{language.toUpperCase()}</span>
                </button>
                <button
                  type="button"
                  className="console-nav-toggle"
                  onClick={() => setTheme(theme === "dark" ? "light" : "dark")}
                  aria-label={
                    theme === "dark"
                      ? t("테마: 어둡게. 밝게로 바꾸기", "Theme: dark. Switch to light")
                      : t("테마: 밝게. 어둡게로 바꾸기", "Theme: light. Switch to dark")
                  }
                  title={
                    theme === "dark" ? t("테마: 어둡게", "Theme: dark") : t("테마: 밝게", "Theme: light")
                  }
                >
                  <ConsoleIcon name={theme === "dark" ? "moon" : "sun"} />
                </button>
              </>
            ) : (
              <>
                <div className="console-nav-setting">
                  <span className="console-nav-icon" aria-hidden="true">
                    <ConsoleIcon name="language" />
                  </span>
                  <span className="console-nav-setting-label">{t("언어", "Language")}</span>
                  <SegmentedControl<LanguagePreference>
                    label={t("언어", "Language")}
                    value={language}
                    options={languageOptions}
                    onChange={setLanguage}
                  />
                </div>
                <div className="console-nav-setting">
                  <span className="console-nav-icon" aria-hidden="true">
                    <ConsoleIcon name={theme === "dark" ? "moon" : "sun"} />
                  </span>
                  <span className="console-nav-setting-label">{t("테마", "Theme")}</span>
                  <SegmentedControl<"light" | "dark">
                    label={t("테마", "Theme")}
                    value={theme}
                    options={[
                      { value: "light", label: <ConsoleIcon name="sun" />, ariaLabel: t("밝게", "Light") },
                      { value: "dark", label: <ConsoleIcon name="moon" />, ariaLabel: t("어둡게", "Dark") },
                    ]}
                    onChange={setTheme}
                  />
                </div>
              </>
            )}
            {navigation.docs ? <ul>{item(navigation.docs)}</ul> : null}
          </div>
        </SidebarNavigation>

        <div className="console-user" title={compact ? `${userName} · ${role}` : undefined}>
          <span className="console-user-avatar" aria-hidden="true">
            {userName.slice(0, 1).toUpperCase()}
          </span>
          <span className="console-user-copy">
            <strong>{userName}</strong>
            <span className="console-user-meta">
              <span className="console-user-role">{role}</span>
              <small>{team ? t(`팀 ${team}`, `Team ${team}`) : t("소속 팀 없음", "No team")}</small>
            </span>
          </span>
          {!mobile ? (
            <button
              type="button"
              className="console-icon-button console-collapse"
              onClick={toggleSidebar}
              aria-label={
                collapsed ? t("사이드바 펼치기", "Expand sidebar") : t("사이드바 접기", "Collapse sidebar")
              }
              title={
                collapsed ? t("사이드바 펼치기", "Expand sidebar") : t("사이드바 접기", "Collapse sidebar")
              }
            >
              <ConsoleIcon name={collapsed ? "expand" : "collapse"} />
            </button>
          ) : null}
        </div>
      </>
    );
  };

  return (
    <>
      <aside
        className="app-sidebar app-sidebar-desktop console-sidebar"
        data-collapsed={collapsed}
        aria-label={t("주 메뉴", "Main menu")}
      >
        {content(false)}
      </aside>
      <Dialog.Root open={mobileOpen} onOpenChange={setMobileOpen}>
        <Dialog.Portal>
          <Dialog.Overlay className="sidebar-scrim" />
          <Dialog.Content
            asChild
            onCloseAutoFocus={(event) => {
              event.preventDefault();
              mobileTriggerRef.current?.focus();
            }}
          >
            <div className="app-sidebar app-sidebar-mobile console-sidebar">{content(true)}</div>
          </Dialog.Content>
        </Dialog.Portal>
      </Dialog.Root>
    </>
  );
}
