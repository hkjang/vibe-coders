import { keepPreviousData, useQuery, type UseQueryResult } from "@tanstack/react-query";

import { useAuth } from "@/app/auth/AuthProvider";
import { apiClient } from "@/shared/api/client";
import type {
  Feedback,
  FeedbackCreate,
  FeedbackKind,
  FeedbackList,
} from "@/shared/api/domains/console-support";
import { endpoints } from "@/shared/api/endpoints";
import { isAppError } from "@/shared/api/error";
import { useFeatureMutationAccess } from "@/shared/feature-access/use-feature-mutation-access";
import { useMutationFeedback } from "@/shared/hooks/use-mutation-feedback";
import { useT } from "@/shared/i18n";
import { consoleErrorMessage } from "@/features/console/docs/console-errors";

import { supportFeatureId } from "./support-model";

const support = endpoints.domains.consoleSupport;

export const supportKeys = { all: ["console", "feedback"] as const };
export const historyPageSize = 10;

export function useMyFeedbackQuery(
  kind: FeedbackKind,
  page: number,
  enabled: boolean,
): UseQueryResult<FeedbackList> {
  const auth = useAuth();
  return useQuery({
    queryKey: [...supportKeys.all, auth.user?.id ?? "", kind, page],
    queryFn: ({ signal }) =>
      apiClient.request(support.feedback, {
        query: { kind, limit: historyPageSize, offset: (page - 1) * historyPageSize },
        signal,
        routeId: supportFeatureId(kind),
      }),
    enabled,
    placeholderData: keepPreviousData,
    retry: false,
  });
}

/** Sends one feedback or inquiry. The draft is the caller's; a failure leaves it alone. */
export function useSubmitFeedback(kind: FeedbackKind, onSent: (row: Feedback) => void) {
  const t = useT();
  const auth = useAuth();
  const routeId = supportFeatureId(kind);
  const access = useFeatureMutationAccess(
    [routeId],
    Boolean(auth.user?.id),
    t(
      "로그인한 계정을 확인할 수 없어 보낼 수 없습니다.",
      "Your account could not be confirmed, so this cannot be sent.",
    ),
  );
  const mutation = useMutationFeedback({
    observation: "feedback",
    mutate: (body: FeedbackCreate) => {
      access.assertCurrent();
      return apiClient.request(support.feedbackCreate, { body, routeId, retryUnauthorized: false });
    },
    invalidates: [supportKeys.all],
    successMessage:
      kind === "feedback"
        ? t("의견을 보냈습니다. 고맙습니다.", "Your feedback was sent. Thank you.")
        : t("문의를 접수했습니다.", "Your inquiry was received."),
    errorFormatter: (error) =>
      isAppError(error) && error.status === 429
        ? t(
            "짧은 시간에 너무 많이 보냈습니다. 잠시 후 다시 보내 주세요. 작성한 내용은 그대로 있습니다.",
            "You have sent too many in a short time. Please try again a little later. Your text is still here.",
          )
        : `${consoleErrorMessage(
            error,
            t,
            t("보내지 못했습니다.", "It could not be sent."),
          )} ${t("작성한 내용은 그대로 있습니다.", "Your text is still here.")}`,
    onSuccess: onSent,
  });
  return { access, mutation };
}
