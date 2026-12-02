import { z } from "zod";

import {
  noticeLevels,
  supportLimits,
  type AdminNotice,
  type NoticeWrite,
} from "@/shared/api/domains/console-support";

import { fromSeoulInput, toSeoulInput } from "./seoul-time";

const linkPattern = /^(https:\/\/|http:\/\/|\/app\/)\S+$/u;

export const noticeFormSchema = z
  .object({
    title: z
      .string()
      .trim()
      .min(1, "제목을 입력하세요.")
      .max(supportLimits.noticeTitle, `제목은 ${String(supportLimits.noticeTitle)}자까지입니다.`),
    body: z
      .string()
      .trim()
      .min(1, "내용을 입력하세요.")
      .max(supportLimits.noticeBody, `내용은 ${String(supportLimits.noticeBody)}자까지입니다.`),
    level: z.enum(noticeLevels),
    pinned: z.boolean(),
    link_url: z
      .string()
      .trim()
      .refine(
        (value) => value === "" || linkPattern.test(value),
        "https://, http:// 또는 /app/ 로 시작해야 합니다.",
      ),
    link_label: z.string().trim().max(60, "링크 이름은 60자까지입니다."),
    /** `datetime-local` values, read as Asia/Seoul. */
    starts_at: z.string(),
    ends_at: z.string(),
    audience_roles: z.array(z.string()),
    enabled: z.boolean(),
  })
  .superRefine((value, context) => {
    const start = fromSeoulInput(value.starts_at);
    const end = fromSeoulInput(value.ends_at);
    if (value.starts_at && !start)
      context.addIssue({ code: "custom", path: ["starts_at"], message: "날짜와 시각을 확인하세요." });
    if (value.ends_at && !end)
      context.addIssue({ code: "custom", path: ["ends_at"], message: "날짜와 시각을 확인하세요." });
    if (start && end && Date.parse(end) <= Date.parse(start))
      context.addIssue({ code: "custom", path: ["ends_at"], message: "종료는 시작보다 뒤여야 합니다." });
  });

export type NoticeFormValues = z.output<typeof noticeFormSchema>;

export const emptyNoticeForm: NoticeFormValues = {
  title: "",
  body: "",
  level: "info",
  pinned: false,
  link_url: "",
  link_label: "",
  starts_at: "",
  ends_at: "",
  audience_roles: [],
  enabled: true,
};

export function noticeFormOf(notice: AdminNotice): NoticeFormValues {
  return {
    title: notice.title,
    body: notice.body,
    level: (noticeLevels as readonly string[]).includes(notice.level)
      ? (notice.level as NoticeFormValues["level"])
      : "info",
    pinned: notice.pinned,
    link_url: notice.link_url,
    link_label: notice.link_label,
    starts_at: toSeoulInput(notice.starts_at),
    ends_at: toSeoulInput(notice.ends_at),
    audience_roles: [...notice.audience_roles],
    enabled: notice.enabled,
  };
}

/** The request body: every field is sent, so clearing a link or a date really clears it. */
export function noticeWriteOf(values: NoticeFormValues): NoticeWrite {
  return {
    title: values.title,
    body: values.body,
    level: values.level,
    pinned: values.pinned,
    link_url: values.link_url,
    link_label: values.link_url ? values.link_label : "",
    starts_at: fromSeoulInput(values.starts_at),
    ends_at: fromSeoulInput(values.ends_at),
    audience_roles: values.audience_roles,
    enabled: values.enabled,
  };
}

export type NoticeState = "off" | "scheduled" | "ended" | "live";

export function noticeState(notice: AdminNotice, now: number): NoticeState {
  if (!notice.enabled) return "off";
  const start = Date.parse(notice.starts_at);
  const end = Date.parse(notice.ends_at);
  if (!Number.isNaN(end) && end <= now) return "ended";
  if (!Number.isNaN(start) && start > now) return "scheduled";
  return "live";
}

export const noticeStateLabels: Readonly<
  Record<NoticeState, { label: string; tone: "info" | "muted" | "success" }>
> = {
  off: { label: "꺼짐", tone: "muted" },
  scheduled: { label: "예약", tone: "info" },
  ended: { label: "종료", tone: "muted" },
  live: { label: "게시 중", tone: "success" },
};

export const noticeLevelLabels: Readonly<Record<(typeof noticeLevels)[number], string>> = {
  info: "안내",
  success: "완료",
  warning: "주의",
  critical: "긴급",
};

/** Roles a notice can be addressed to; a notice may still carry a role not listed here. */
export const audienceRoles = [
  "developer",
  "team_manager",
  "team_admin",
  "viewer",
  "operator",
  "service_account",
  "admin",
] as const;
