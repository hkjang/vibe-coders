import { migrationRegistry } from "@/config/migration-registry";
import {
  feedbackStatuses,
  type FeedbackKind,
  type FeedbackStatus,
} from "@/shared/api/domains/console-support";
import type { Translate } from "@/shared/i18n";

export type StatusTone = "danger" | "info" | "muted" | "success" | "warning";

export function feedbackStatusOf(status: string): FeedbackStatus {
  return (feedbackStatuses as readonly string[]).includes(status) ? (status as FeedbackStatus) : "open";
}

export function feedbackStatusTone(status: string): StatusTone {
  switch (feedbackStatusOf(status)) {
    case "in_progress":
      return "warning";
    case "answered":
      return "success";
    case "closed":
      return "muted";
    default:
      return "info";
  }
}

export function feedbackStatusLabel(status: string, t: Translate): string {
  switch (feedbackStatusOf(status)) {
    case "in_progress":
      return t("확인 중", "In progress");
    case "answered":
      return t("답변 완료", "Answered");
    case "closed":
      return t("종료", "Closed");
    default:
      return t("접수", "Received");
  }
}

export function feedbackCategoryLabel(category: string, t: Translate): string {
  switch (category) {
    case "ui":
      return t("화면·사용성", "Interface");
    case "quality":
      return t("응답 품질", "Answer quality");
    case "feature":
      return t("기능 제안", "Feature request");
    case "account":
      return t("계정", "Account");
    case "key":
      return t("API 키", "API keys");
    case "billing":
      return t("비용·한도", "Cost and limits");
    case "error":
      return t("오류", "Errors");
    case "other":
      return t("기타", "Other");
    default:
      return category || t("기타", "Other");
  }
}

export const defaultCategory: Readonly<Record<FeedbackKind, string>> = {
  feedback: "ui",
  inquiry: "account",
};

const ownFeatures: Readonly<Record<FeedbackKind, string>> = {
  feedback: "my.feedback",
  inquiry: "my.contact",
};

export const supportFeatureId = (kind: FeedbackKind): string => ownFeatures[kind];

/**
 * The screen the user was on before opening this form, as an app path. It comes from
 * the list of recently opened screens the shell already keeps, so it is a menu path
 * only: never a query string, an identifier or anything the user typed.
 */
export function previousScreenPath(recentFeatures: readonly string[], kind: FeedbackKind): string {
  const previous = recentFeatures.find((id) => id !== ownFeatures[kind]);
  return migrationRegistry.find((feature) => feature.featureId === previous)?.appPath ?? "";
}
