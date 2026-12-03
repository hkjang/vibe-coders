import { createContext, useCallback, useContext } from "react";
import { useLocation, useNavigate } from "react-router";

import type { AuthContextValue } from "@/app/auth/AuthProvider";
import { isConsoleFeature, roleTitleEn } from "@/app/layouts/console-navigation";
import { featureByPath, registryFromBootstrap, type MigrationFeature } from "@/config/migration-registry";
import { managedRoleLabel } from "@/config/ui-labels";
import type { AuthUser, UIViewPreview } from "@/shared/api/schemas";
import type { LanguagePreference, ViewMode } from "@/shared/stores/preferences";

// An administrator can look at the console as a user of another role
// (docs/USER_CONSOLE_DESIGN.md §6). It is a view, not impersonation: requests still
// carry the administrator's own token, so the user console shows their own data, and
// the server grants exactly what it granted before. Only what the shell offers changes.

/** The first server release that answers `view_as_role` with a role preview. */
export const viewAsMinimumVersion = "v0.86.188";

/** Built-in roles without admin:read, offered when the server cannot list roles. */
export const fallbackViewAsRoles: readonly string[] = ["developer", "team_manager", "service_account"];

/** Only an account that can read the administrator surface has a mode to switch. */
export function canUseUserMode(user: Pick<AuthUser, "scopes"> | undefined): boolean {
  return Boolean(user?.scopes.includes("admin:read"));
}

/** User mode belongs to the account that chose it; any other account sees admin mode. */
export function isUserModeActive(
  state: { viewMode: ViewMode; viewModeAccount: string },
  user: Pick<AuthUser, "id" | "scopes"> | undefined,
): boolean {
  return (
    state.viewMode === "user" &&
    Boolean(user?.id) &&
    state.viewModeAccount === user?.id &&
    canUseUserMode(user)
  );
}

const isAdminScope = (scope: string | undefined): boolean => Boolean(scope?.startsWith("admin:"));

/**
 * The view when the server sends no role preview (an older server, or a role it
 * refused): the administrator's own features without those that need an admin scope.
 */
export function withoutAdminScopes(features: readonly MigrationFeature[]): MigrationFeature[] {
  return features.map((feature) =>
    isAdminScope(feature.requiredPermission)
      ? { ...feature, serverAvailable: false, availabilityReason: "permission_denied" }
      : feature,
  );
}

/** What the screens see in user mode. Without a preview, admin scopes are dropped. */
export function userModeAuth(real: AuthContextValue, preview: UIViewPreview | undefined): AuthContextValue {
  const user = real.user;
  if (!user) return real;
  const capabilities = { ...real.capabilities, raw_prompt_view: false };
  if (preview) {
    return {
      ...real,
      user: { ...user, role: preview.role, roles: [preview.role], scopes: [...preview.scopes] },
      features: registryFromBootstrap(preview.migration_registry),
      defaultEntry: preview.default_entry,
      capabilities,
    };
  }
  return {
    ...real,
    user: { ...user, scopes: user.scopes.filter((scope) => !isAdminScope(scope)) },
    features: withoutAdminScopes(real.features),
    capabilities,
  };
}

/** A role's name in the display language. Built-in roles have one; custom roles keep the server's. */
export function viewRoleLabel(
  role: string,
  serverLabel: string | undefined,
  language: LanguagePreference,
): string {
  const known = managedRoleLabel(role) !== role;
  if (known) return language === "en" ? roleTitleEn(role) : managedRoleLabel(role);
  return serverLabel || role;
}

export type PreviewState = "loading" | "ready" | "unsupported" | "refused" | "failed";

export interface ViewModeValue {
  /** The signed-in account may switch modes (it has admin:read). */
  available: boolean;
  /** The console is shown as a user of `role`. */
  active: boolean;
  role: string;
  roles: readonly { id: string; label: string }[];
  preview: PreviewState;
  /** The signed-in account as the server reports it, whatever the mode. */
  realUser: AuthUser | undefined;
  enter: () => void;
  exit: () => void;
  setRole: (role: string) => void;
}

const noop = (): void => undefined;

export const ViewModeContext = createContext<ViewModeValue>({
  available: false,
  active: false,
  role: "developer",
  roles: [],
  preview: "loading",
  realUser: undefined,
  enter: noop,
  exit: noop,
  setRole: noop,
});

export function useViewMode(): ViewModeValue {
  return useContext(ViewModeContext);
}

/**
 * Switches modes from a control. Entering user mode from a user console screen stays
 * there; from any other screen it goes to the user's home. Leaving keeps the address,
 * so the screen the gate stood in for opens as an administrator.
 */
export function useViewModeToggle(): () => void {
  const { active, enter, exit } = useViewMode();
  const navigate = useNavigate();
  const { pathname } = useLocation();
  return useCallback(() => {
    if (active) {
      exit();
      return;
    }
    enter();
    const current = featureByPath(pathname);
    if (!current || !isConsoleFeature(current.featureId)) void navigate("/");
  }, [active, enter, exit, navigate, pathname]);
}
