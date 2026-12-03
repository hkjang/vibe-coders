import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { useCallback, useMemo, type PropsWithChildren } from "react";

import { useAuth } from "@/app/auth/AuthProvider";
import { AuthViewContext } from "@/app/auth/auth-view-context";
import { apiClient } from "@/shared/api/client";
import { endpoints } from "@/shared/api/endpoints";
import { isAppError } from "@/shared/api/error";
import { usePreferences } from "@/shared/stores/preferences";

import {
  canUseUserMode,
  fallbackViewAsRoles,
  isUserModeActive,
  userModeAuth,
  ViewModeContext,
  type PreviewState,
  type ViewModeValue,
} from "./view-mode";

/**
 * Lets an administrator see the shell as a user of another role. In user mode the
 * screens below read a narrowed authority (the previewed role's scopes and features);
 * the token, the API client and the server's decisions stay the administrator's own.
 */
export function ViewModeProvider({ children }: PropsWithChildren): React.JSX.Element {
  const auth = useAuth();
  const viewMode = usePreferences((state) => state.viewMode);
  const viewModeAccount = usePreferences((state) => state.viewModeAccount);
  const role = usePreferences((state) => state.viewAsRole);
  const enterUserMode = usePreferences((state) => state.enterUserMode);
  const exit = usePreferences((state) => state.exitUserMode);
  const setRole = usePreferences((state) => state.setViewAsRole);
  const realUser = auth.user;
  const accountId = realUser?.id;
  const available = canUseUserMode(realUser);
  const active = isUserModeActive({ viewMode, viewModeAccount }, realUser);

  const preview = useQuery({
    queryKey: ["ui-bootstrap", "view-as", accountId, role],
    queryFn: ({ signal }) =>
      apiClient.request(endpoints.uiBootstrap, {
        query: { view_as_role: role },
        signal,
        routeId: "shell.view-as",
      }),
    enabled: active,
    // A role switch keeps the previous menu until the new one arrives.
    placeholderData: keepPreviousData,
    staleTime: 60_000,
    retry: false,
  });
  const previewData = preview.data?.preview?.role === role ? preview.data.preview : undefined;
  const previewState: PreviewState = previewData
    ? "ready"
    : preview.isError
      ? isAppError(preview.error) && preview.error.status === 400
        ? "refused"
        : "failed"
      : preview.data && !preview.data.preview
        ? "unsupported"
        : "loading";
  // A role switch keeps the previous role's menu until the new one arrives. Before the
  // first preview, for a refused role, or on an older server, the administrator's own
  // screens without the administrator-only ones are shown.
  const shownPreview = preview.data?.preview;

  const enter = useCallback(() => {
    if (accountId) enterUserMode(accountId);
  }, [accountId, enterUserMode]);
  const serverRoles = preview.data?.preview?.roles;
  const roles = useMemo(
    () => serverRoles ?? fallbackViewAsRoles.map((id) => ({ id, label: id })),
    [serverRoles],
  );

  const value = useMemo<ViewModeValue>(
    () => ({
      available,
      active,
      role,
      roles,
      preview: previewState,
      realUser,
      enter,
      exit,
      setRole,
    }),
    [active, available, enter, exit, previewState, realUser, role, roles, setRole],
  );
  const viewAuth = useMemo(
    () => (active ? userModeAuth(auth, shownPreview) : undefined),
    [active, auth, shownPreview],
  );

  return (
    <ViewModeContext.Provider value={value}>
      {/* Always the same element, so switching modes never remounts the open screen. */}
      <AuthViewContext.Provider value={viewAuth}>{children}</AuthViewContext.Provider>
    </ViewModeContext.Provider>
  );
}
