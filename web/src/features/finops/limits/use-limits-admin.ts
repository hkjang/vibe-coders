import { keepPreviousData, useQuery } from "@tanstack/react-query";

import { useAuth } from "@/app/auth/AuthProvider";
import { apiClient } from "@/shared/api/client";
import type {
  LimitBulkRequest,
  LimitDefaultsWrite,
  LimitKeyDetail,
  LimitKeyQuery,
  LimitTargetWrite,
  LimitUserDetail,
  LimitUserQuery,
  LiveQuery,
} from "@/shared/api/domains/limits-admin";
import { withPathParams } from "@/shared/api/endpoint-factory";
import { endpoints } from "@/shared/api/endpoints";
import { isAppError } from "@/shared/api/error";
import { safeAppErrorMessage } from "@/shared/errors/operational-messages";
import { useFeatureMutationAccess } from "@/shared/feature-access/use-feature-mutation-access";
import {
  assertFeatureRead,
  featureOwnedKey,
  type FeatureReadOwner,
} from "@/shared/hooks/use-feature-read-owner";
import { useMutationFeedback } from "@/shared/hooks/use-mutation-feedback";

import type { LimitScope } from "./limits-model";

const api = endpoints.domains.limitsAdmin;
export const limitsRouteId = "finops.limits";
export const limitsMarker = "limits-admin-read";
export const limitsPageSize = 25;

export const limitsKeys = {
  all: ["finops", "limits"] as const,
  users: ["finops", "limits", "users"] as const,
  keys: ["finops", "limits", "keys"] as const,
  detail: ["finops", "limits", "detail"] as const,
  defaults: ["finops", "limits", "defaults"] as const,
  live: ["finops", "limits", "live"] as const,
  teams: ["finops", "limits", "teams"] as const,
};

const requestOptions = { routeId: limitsRouteId } as const;

export function useLimitUsers(owner: FeatureReadOwner, query: LimitUserQuery, enabled: boolean) {
  return useQuery({
    queryKey: featureOwnedKey([...limitsKeys.users, query], owner),
    enabled: enabled && owner.readable,
    retry: false,
    placeholderData: keepPreviousData,
    queryFn: async ({ signal }) => {
      assertFeatureRead(owner, signal);
      const result = await apiClient.request(api.users, { ...requestOptions, query, signal });
      assertFeatureRead(owner, signal);
      return result;
    },
  });
}

export function useLimitKeys(owner: FeatureReadOwner, query: LimitKeyQuery, enabled: boolean) {
  return useQuery({
    queryKey: featureOwnedKey([...limitsKeys.keys, query], owner),
    enabled: enabled && owner.readable,
    retry: false,
    placeholderData: keepPreviousData,
    queryFn: async ({ signal }) => {
      assertFeatureRead(owner, signal);
      const result = await apiClient.request(api.keys, { ...requestOptions, query, signal });
      assertFeatureRead(owner, signal);
      return result;
    },
  });
}

export function useLimitUserDetail(owner: FeatureReadOwner, id: string) {
  return useQuery({
    queryKey: featureOwnedKey([...limitsKeys.detail, "user", id], owner),
    enabled: Boolean(id) && owner.readable,
    retry: false,
    queryFn: async ({ signal }) => {
      assertFeatureRead(owner, signal);
      const result = await apiClient.request(withPathParams(api.user, { id }), { ...requestOptions, signal });
      assertFeatureRead(owner, signal);
      return result;
    },
  });
}

export function useLimitKeyDetail(owner: FeatureReadOwner, id: string) {
  return useQuery({
    queryKey: featureOwnedKey([...limitsKeys.detail, "api_key", id], owner),
    enabled: Boolean(id) && owner.readable,
    retry: false,
    queryFn: async ({ signal }) => {
      assertFeatureRead(owner, signal);
      const result = await apiClient.request(withPathParams(api.key, { id }), { ...requestOptions, signal });
      assertFeatureRead(owner, signal);
      return result;
    },
  });
}

export function useLimitDefaults(owner: FeatureReadOwner, enabled: boolean) {
  return useQuery({
    queryKey: featureOwnedKey(limitsKeys.defaults, owner),
    enabled: enabled && owner.readable,
    retry: false,
    queryFn: async ({ signal }) => {
      assertFeatureRead(owner, signal);
      const result = await apiClient.request(api.defaults, { ...requestOptions, signal });
      assertFeatureRead(owner, signal);
      return result;
    },
  });
}

/** How often the live tab polls while it is visible and not paused. */
export const liveRefreshMs = 5_000;

/**
 * Live usage. Polls every five seconds while `live` is on; the browser stops polling a
 * hidden tab, and the server shares one database read among pollers.
 */
export function useLimitLive(owner: FeatureReadOwner, query: LiveQuery, enabled: boolean, live: boolean) {
  return useQuery({
    queryKey: featureOwnedKey([...limitsKeys.live, query], owner),
    enabled: enabled && owner.readable,
    retry: false,
    placeholderData: keepPreviousData,
    refetchInterval: live ? liveRefreshMs : false,
    refetchIntervalInBackground: false,
    queryFn: async ({ signal }) => {
      assertFeatureRead(owner, signal);
      const result = await apiClient.request(api.live, { ...requestOptions, query, signal });
      assertFeatureRead(owner, signal);
      return result;
    },
  });
}

/** Registered teams for the team filter; a team admin only ever sees its own. */
export function useLimitTeams(owner: FeatureReadOwner, enabled: boolean) {
  return useQuery({
    queryKey: featureOwnedKey(limitsKeys.teams, owner),
    enabled: enabled && owner.readable,
    retry: false,
    staleTime: 60_000,
    queryFn: async ({ signal }) => {
      assertFeatureRead(owner, signal);
      const result = await apiClient.request(endpoints.domains.access.teams.list, {
        ...requestOptions,
        signal,
      });
      assertFeatureRead(owner, signal);
      return result.auth_teams;
    },
  });
}

const writeScopeReason = "한도를 변경하려면 admin:write 권한이 필요합니다.";
export const teamAdminDefaultsReason =
  "팀 관리자는 기본값을 바꿀 수 없습니다. 기본값은 전체 관리자가 관리합니다.";
/** A team admin may only tighten limits; the server refuses anything else (403). */
export const teamAdminTightenNotice = "팀 관리자는 한도를 낮추기만 할 수 있습니다";
export const conflictMessage =
  "다른 관리자가 먼저 이 한도를 바꿨습니다. 최신 값을 다시 불러온 뒤 확인하고 저장하세요.";

const limitErrorMessages: Readonly<Record<string, string>> = {
  limit_conflict: conflictMessage,
  limit_target_not_found: "대상을 찾지 못했습니다. 삭제·폐기되었거나 내 팀의 사용자·키가 아닙니다.",
  admin_write_required: writeScopeReason,
  team_scope_denied: teamAdminDefaultsReason,
};
export const limitErrorFormatter = (error: unknown, fallback: string): string =>
  limitLoosenMessage(error) ??
  (isAppError(error) && error.code ? limitErrorMessages[error.code] : undefined) ??
  safeAppErrorMessage(error, fallback);

/** The server's message for a team admin's loosening change: it names the field. */
export function limitLoosenMessage(error: unknown): string | undefined {
  if (!isAppError(error) || error.code !== "limit_loosen_forbidden") return undefined;
  return error.message.startsWith(teamAdminTightenNotice) ? error.message : teamAdminTightenNotice + ".";
}

const keyStatusErrorMessages: Readonly<Record<string, string>> = {
  key_update_conflict: "다른 관리자가 먼저 이 키를 바꿨습니다. 목록이 새로 고쳐지면 다시 시도하세요.",
  team_scope_denied: "내 팀의 키만 일시정지할 수 있습니다.",
  role_escalation_denied: "내 역할보다 높은 역할의 키는 바꿀 수 없습니다.",
  api_key_not_found: "키를 찾지 못했습니다. 이미 폐기되었을 수 있습니다.",
};
export const keyStatusErrorFormatter = (error: unknown, fallback: string): string =>
  (isAppError(error) && error.code ? keyStatusErrorMessages[error.code] : undefined) ??
  safeAppErrorMessage(error, fallback);

export const isLimitConflict = (error: unknown): boolean =>
  isAppError(error) && error.code === "limit_conflict";

/**
 * Writes need `admin:write`; a team admin may change its own team's users and keys
 * (the server narrows it) but never the defaults. The server decides; this only
 * explains a disabled control.
 */
export function useLimitWrites() {
  const auth = useAuth();
  const signedOut = auth.mode !== "authenticated";
  const hasWrite = auth.user ? auth.user.scopes.includes("admin:write") : signedOut;
  const teamAdmin = auth.user?.role === "team_admin";
  const targetAccess = useFeatureMutationAccess([limitsRouteId], hasWrite || teamAdmin, writeScopeReason);
  const defaultsAccess = useFeatureMutationAccess(
    [limitsRouteId],
    hasWrite && !teamAdmin,
    teamAdmin ? teamAdminDefaultsReason : writeScopeReason,
  );
  const options = { ...requestOptions, retryUnauthorized: false } as const;

  const saveTarget = useMutationFeedback({
    observation: "save",
    mutate: async ({
      scope,
      id,
      body,
    }: {
      scope: LimitScope;
      id: string;
      body: LimitTargetWrite;
    }): Promise<LimitUserDetail | LimitKeyDetail> => {
      targetAccess.assertCurrent();
      if (scope === "user")
        return apiClient.request(withPathParams(api.userUpdate, { id }), { ...options, body });
      return apiClient.request(withPathParams(api.keyUpdate, { id }), { ...options, body });
    },
    invalidates: [limitsKeys.all],
    successMessage: "한도를 저장했습니다.",
    errorMessage: "한도를 저장하지 못했습니다.",
    errorFormatter: limitErrorFormatter,
  });
  // A preview writes nothing: no success toast, no invalidation.
  const previewBulk = useMutationFeedback({
    observation: false,
    mutate: (body: LimitBulkRequest) => {
      targetAccess.assertCurrent();
      return apiClient.request(api.bulk, { ...options, body: { ...body, dry_run: true } });
    },
    errorMessage: "미리보기를 만들지 못했습니다.",
    errorFormatter: limitErrorFormatter,
  });
  const applyBulk = useMutationFeedback({
    observation: "save",
    mutate: (body: LimitBulkRequest) => {
      targetAccess.assertCurrent();
      return apiClient.request(api.bulk, { ...options, body: { ...body, dry_run: false } });
    },
    invalidates: [limitsKeys.all],
    successMessage: (result) => `${String(result.affected)}개 대상에 적용했습니다.`,
    errorMessage: "일괄 변경을 적용하지 못했습니다.",
    errorFormatter: limitErrorFormatter,
  });
  const saveDefaults = useMutationFeedback({
    observation: "save",
    mutate: (body: LimitDefaultsWrite) => {
      defaultsAccess.assertCurrent();
      return apiClient.request(api.defaultsUpdate, { ...options, body });
    },
    invalidates: [limitsKeys.all],
    successMessage: "기본값을 저장했습니다.",
    errorMessage: "기본값을 저장하지 못했습니다.",
    errorFormatter: limitErrorFormatter,
  });
  // Suspending or resuming a key goes through the key's own audited edit: the server
  // checks the revision the live answer carried, the caller's role and team, and
  // records the reason. A suspended key is refused on its next request.
  const setKeyStatus = useMutationFeedback({
    observation: "save",
    mutate: ({
      id,
      status,
      reason,
      revision,
    }: {
      id: string;
      status: "active" | "disabled";
      reason: string;
      revision: string;
    }) => {
      targetAccess.assertCurrent();
      return apiClient.request(withPathParams(endpoints.domains.access.apiKeys.update, { id }), {
        ...options,
        body: { status, review: { reason, expected_revision: revision } },
      });
    },
    invalidates: [limitsKeys.all, ["access"]],
    successMessage: (_result, variables) =>
      variables.status === "disabled" ? "키를 일시정지했습니다." : "키를 다시 사용하게 했습니다.",
    errorMessage: "키 상태를 바꾸지 못했습니다.",
    errorFormatter: keyStatusErrorFormatter,
  });
  return {
    targetAccess,
    defaultsAccess,
    saveTarget,
    previewBulk,
    applyBulk,
    saveDefaults,
    setKeyStatus,
    teamAdmin,
  };
}
export type LimitWrites = ReturnType<typeof useLimitWrites>;
