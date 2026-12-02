import { keepPreviousData, useQuery } from "@tanstack/react-query";

import { useAuth } from "@/app/auth/AuthProvider";
import { noticeKeys } from "@/features/console/notices/notice-queries";
import { apiClient } from "@/shared/api/client";
import type { AdminFeedbackQuery, FeedbackUpdate, NoticeWrite } from "@/shared/api/domains/console-support";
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

const admin = endpoints.domains.consoleSupport.admin;
export const supportAdminRouteId = "system.support";
export const supportAdminMarker = "support-admin-read";
export const feedbackPageSize = 20;

export const supportAdminKeys = {
  all: ["system", "support"] as const,
  notices: ["system", "support", "notices"] as const,
  feedback: ["system", "support", "feedback"] as const,
  summary: ["system", "support", "feedback-summary"] as const,
};

export function useAdminNotices(owner: FeatureReadOwner, enabled: boolean) {
  return useQuery({
    queryKey: featureOwnedKey(supportAdminKeys.notices, owner),
    enabled: enabled && owner.readable,
    retry: false,
    queryFn: async ({ signal }) => {
      assertFeatureRead(owner, signal);
      const result = await apiClient.request(admin.notices, { signal, routeId: supportAdminRouteId });
      assertFeatureRead(owner, signal);
      return result;
    },
  });
}

export function useAdminFeedback(owner: FeatureReadOwner, query: AdminFeedbackQuery, enabled: boolean) {
  return useQuery({
    queryKey: featureOwnedKey([...supportAdminKeys.feedback, query], owner),
    enabled: enabled && owner.readable,
    retry: false,
    placeholderData: keepPreviousData,
    queryFn: async ({ signal }) => {
      assertFeatureRead(owner, signal);
      const result = await apiClient.request(admin.feedback, {
        query,
        signal,
        routeId: supportAdminRouteId,
      });
      assertFeatureRead(owner, signal);
      return result;
    },
  });
}

export function useAdminFeedbackSummary(owner: FeatureReadOwner, enabled: boolean) {
  return useQuery({
    queryKey: featureOwnedKey(supportAdminKeys.summary, owner),
    enabled: enabled && owner.readable,
    retry: false,
    queryFn: async ({ signal }) => {
      assertFeatureRead(owner, signal);
      const result = await apiClient.request(admin.feedbackSummary, {
        signal,
        routeId: supportAdminRouteId,
      });
      assertFeatureRead(owner, signal);
      return result;
    },
  });
}

const writeScopeReason = "공지와 답변을 변경하려면 admin:write 권한이 필요합니다.";
export const teamAdminNoticeReason =
  "팀 관리자는 공지를 작성·수정·삭제할 수 없습니다. 공지는 전체 관리자가 관리합니다.";
const supportErrorMessages: Readonly<Record<string, string>> = {
  notice_scope_denied: teamAdminNoticeReason,
  feedback_not_found: "이 항목을 찾지 못했습니다. 삭제되었거나 내 팀의 피드백·문의가 아닙니다.",
};
const supportErrorFormatter = (error: unknown, fallback: string): string =>
  (isAppError(error) && error.code ? supportErrorMessages[error.code] : undefined) ??
  safeAppErrorMessage(error, fallback);

/**
 * Notice writes need `admin:write` and are refused to a team admin (403
 * `notice_scope_denied`). A team admin may still reply to its own team's feedback
 * without `admin:write`. The server decides; this only explains a disabled button.
 */
export function useSupportAdminWrites() {
  const auth = useAuth();
  const signedOut = auth.mode !== "authenticated";
  const hasWrite = auth.user ? auth.user.scopes.includes("admin:write") : signedOut;
  const teamAdmin = auth.user?.role === "team_admin";
  const noticeAccess = useFeatureMutationAccess(
    [supportAdminRouteId],
    hasWrite && !teamAdmin,
    teamAdmin ? teamAdminNoticeReason : writeScopeReason,
  );
  const feedbackAccess = useFeatureMutationAccess(
    [supportAdminRouteId],
    hasWrite || teamAdmin,
    writeScopeReason,
  );
  const options = { routeId: supportAdminRouteId, retryUnauthorized: false } as const;
  const saveNotice = useMutationFeedback({
    observation: "save",
    mutate: ({ id, body }: { id: string; body: NoticeWrite }) => {
      noticeAccess.assertCurrent();
      return id
        ? apiClient.request(withPathParams(admin.noticeUpdate, { id }), { ...options, body })
        : apiClient.request(admin.noticeCreate, { ...options, body });
    },
    invalidates: [supportAdminKeys.notices, noticeKeys.all],
    successMessage: (_result, variables) => (variables.id ? "공지를 수정했습니다." : "공지를 등록했습니다."),
    errorMessage: "공지를 저장하지 못했습니다.",
    errorFormatter: supportErrorFormatter,
  });
  const deleteNotice = useMutationFeedback({
    observation: "delete",
    mutate: (id: string) => {
      noticeAccess.assertCurrent();
      return apiClient.request(withPathParams(admin.noticeDelete, { id }), options);
    },
    invalidates: [supportAdminKeys.notices, noticeKeys.all],
    successMessage: "공지를 삭제했습니다.",
    errorMessage: "공지를 삭제하지 못했습니다.",
    errorFormatter: supportErrorFormatter,
  });
  const updateFeedback = useMutationFeedback({
    observation: "save",
    mutate: ({ id, body }: { id: string; body: FeedbackUpdate }) => {
      feedbackAccess.assertCurrent();
      return apiClient.request(withPathParams(admin.feedbackUpdate, { id }), { ...options, body });
    },
    invalidates: [supportAdminKeys.feedback, supportAdminKeys.summary],
    successMessage: "답변과 상태를 저장했습니다.",
    errorMessage: "저장하지 못했습니다.",
    errorFormatter: supportErrorFormatter,
  });
  return { noticeAccess, feedbackAccess, saveNotice, deleteNotice, updateFeedback };
}
