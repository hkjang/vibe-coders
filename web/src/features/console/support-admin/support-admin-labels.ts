import type { FeedbackStatus } from "@/shared/api/domains/console-support";
import type { Translate } from "@/shared/i18n";

// The administrator screens stay Korean; shared label functions take this translator.
export const ko: Translate = (korean) => korean;

export const kindLabels: Readonly<Record<string, string>> = { feedback: "피드백", inquiry: "문의" };

export const adminStatusLabels: Readonly<
  Record<FeedbackStatus, { label: string; tone: "info" | "muted" | "success" | "warning" }>
> = {
  open: { label: "접수", tone: "info" },
  in_progress: { label: "확인 중", tone: "warning" },
  answered: { label: "답변 완료", tone: "success" },
  closed: { label: "종료", tone: "muted" },
};
