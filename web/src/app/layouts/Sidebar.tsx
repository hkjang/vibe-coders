import * as Dialog from "@radix-ui/react-dialog";
import { ChevronDown, ChevronLeft, ChevronRight, Star, X } from "lucide-react";
import { Fragment, useEffect, useRef, type RefObject } from "react";
import { NavLink } from "react-router";

import { featurePath } from "@/config/migration-registry";
import { navigationGroups } from "@/config/navigation";
import { navigationStatusLabel, uiLabels } from "@/config/ui-labels";
import { MigrationStatusBadge } from "@/shared/components/page/MigrationStatus";
import { Button } from "@/shared/components/ui/Button";
import { usePreferences } from "@/shared/stores/preferences";
import { useLanguage } from "@/shared/i18n";
import { featureTitle, groupTitle } from "./console-navigation";
import { navigationLabels as labels } from "./navigation-labels";
import { orderedNavigationItems, useNavigationItems, type NavigationItem } from "./use-navigation-items";
import { SidebarNavigation } from "./SidebarNavigation";

interface SidebarProps {
  mobileTriggerRef: RefObject<HTMLButtonElement | null>;
  onManageFavorites: (trigger: HTMLButtonElement, mobile: boolean) => void;
}

export function Sidebar({ mobileTriggerRef, onManageFavorites }: SidebarProps): React.JSX.Element {
  const collapsed = usePreferences((state) => state.sidebarCollapsed);
  const mobileOpen = usePreferences((state) => state.mobileSidebarOpen);
  const collapsedGroups = usePreferences((state) => state.collapsedGroups);
  const toggleSidebar = usePreferences((state) => state.toggleSidebar);
  const setMobileOpen = usePreferences((state) => state.setMobileSidebarOpen);
  const toggleGroup = usePreferences((state) => state.toggleGroup);
  const favoriteIds = usePreferences((state) => state.favoriteFeatures);
  const available = useNavigationItems();
  const favorites = orderedNavigationItems(favoriteIds, available);
  const menuSignature = JSON.stringify(
    available.map(({ feature, effective }) => [feature.featureId, feature.title, effective.status]),
  );
  const openingFavorites = useRef(false);
  const language = useLanguage();

  const renderItem = ({ feature: registered, effective }: NavigationItem, mobile: boolean) => {
    // The user console screens carry an English name; every other title stays as registered.
    const feature = { ...registered, title: featureTitle(registered, language) };
    return (
      <li key={feature.featureId}>
        <NavLink
          to={featurePath(feature)}
          aria-label={[feature.title, navigationStatusLabel(effective.status)].filter(Boolean).join(" ")}
          title={
            !mobile && collapsed
              ? [feature.title, navigationStatusLabel(effective.status)].filter(Boolean).join(" ")
              : undefined
          }
          onClick={() => {
            if (mobile) setMobileOpen(false);
          }}
        >
          <span className="nav-icon" aria-hidden="true">
            {feature.title.slice(0, 1)}
          </span>
          <span className="nav-copy sidebar-item-copy">
            <span className="sidebar-item-title">{feature.title}</span>
            {effective.status !== "stable" ? <MigrationStatusBadge status={effective.status} /> : null}
          </span>
        </NavLink>
      </li>
    );
  };

  useEffect(() => {
    const query = window.matchMedia("(max-width: 63.9375rem)");
    const closeOnDesktop = (event: MediaQueryListEvent): void => {
      if (!event.matches) setMobileOpen(false);
    };
    query.addEventListener("change", closeOnDesktop);
    return () => query.removeEventListener("change", closeOnDesktop);
  }, [setMobileOpen]);

  const content = (mobile: boolean): React.JSX.Element => (
    <>
      {mobile ? (
        <>
          <Dialog.Title className="sr-only">주 메뉴</Dialog.Title>
          <Dialog.Description className="sr-only">도메인별 관리 화면으로 이동합니다.</Dialog.Description>
        </>
      ) : null}
      <div className="sidebar-brand">
        <span className="brand-mark" aria-hidden="true">
          V
        </span>
        <span className="sidebar-brand-copy">
          <strong>Vibe Coders</strong>
          <small>{uiLabels.nextConsole}</small>
        </span>
        {mobile ? (
          <Dialog.Close asChild>
            <Button className="sidebar-mobile-close" size="icon" variant="ghost" aria-label="탐색 메뉴 닫기">
              <X aria-hidden="true" />
            </Button>
          </Dialog.Close>
        ) : null}
      </div>

      <SidebarNavigation mobile={mobile} collapsed={!mobile && collapsed} menuSignature={menuSignature}>
        <div className="sidebar-favorites-heading">
          <span className="nav-copy">{labels.favorites}</span>
          <Button
            size="icon"
            variant="ghost"
            aria-label={labels.manage}
            title={labels.manage}
            onClick={(event) => {
              openingFavorites.current = mobile;
              onManageFavorites(event.currentTarget, mobile);
            }}
          >
            <Star aria-hidden="true" />
          </Button>
        </div>
        {favorites.length ? (
          <ul aria-label={labels.favorites}>{favorites.map((item) => renderItem(item, mobile))}</ul>
        ) : (
          <p className="sidebar-favorites-empty nav-copy">자주 쓰는 메뉴를 별 버튼으로 고정하세요.</p>
        )}
        {navigationGroups.map((group) => {
          const items = available.filter(({ feature }) => feature.group === group);
          if (!items.length) return null;
          const groupCollapsed = collapsedGroups.includes(group);
          return (
            <Fragment key={group}>
              <button
                className="sidebar-group"
                onClick={() => toggleGroup(group)}
                aria-expanded={!groupCollapsed}
                title={!mobile && collapsed ? groupTitle(group, language) : undefined}
              >
                <span>{groupTitle(group, language)}</span>
                <ChevronDown aria-hidden="true" data-collapsed={groupCollapsed} />
              </button>
              {!groupCollapsed ? <ul>{items.map((item) => renderItem(item, mobile))}</ul> : null}
            </Fragment>
          );
        })}
      </SidebarNavigation>

      {!mobile ? (
        <div className="sidebar-footer">
          <Button
            variant="ghost"
            onClick={toggleSidebar}
            aria-label={collapsed ? "사이드바 펼치기" : "사이드바 접기"}
          >
            {collapsed ? <ChevronRight aria-hidden="true" /> : <ChevronLeft aria-hidden="true" />}
            <span className="nav-copy">사이드바 접기</span>
          </Button>
        </div>
      ) : null}
    </>
  );

  return (
    <>
      <aside className="app-sidebar app-sidebar-desktop" data-collapsed={collapsed} aria-label="주 메뉴">
        {content(false)}
      </aside>
      <Dialog.Root open={mobileOpen} onOpenChange={setMobileOpen}>
        <Dialog.Portal>
          <Dialog.Overlay className="sidebar-scrim" />
          <Dialog.Content
            asChild
            onCloseAutoFocus={(event) => {
              event.preventDefault();
              if (!openingFavorites.current) mobileTriggerRef.current?.focus();
              openingFavorites.current = false;
            }}
          >
            <div className="app-sidebar app-sidebar-mobile">{content(true)}</div>
          </Dialog.Content>
        </Dialog.Portal>
      </Dialog.Root>
    </>
  );
}
