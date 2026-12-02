import { z } from "zod";

import { operation, type WithQuery } from "@/shared/api/endpoint-factory";
import type {
  DeleteAdminNoticesIdData,
  DeleteAdminNoticesIdResponse,
  GetAdminFeedbackData,
  GetAdminFeedbackResponse,
  GetAdminFeedbackSummaryData,
  GetAdminFeedbackSummaryResponse,
  GetAdminNoticesData,
  GetAdminNoticesResponse,
  GetMeFeedbackData,
  GetMeFeedbackResponse,
  GetMeNoticesData,
  GetMeNoticesResponse,
  PatchAdminFeedbackIdData,
  PatchAdminFeedbackIdResponse,
  PostAdminNoticesData,
  PostAdminNoticesResponse,
  PostMeFeedbackData,
  PostMeFeedbackResponse,
  PostMeNoticesIdReadData,
  PostMeNoticesIdReadResponse,
  PutAdminNoticesIdData,
  PutAdminNoticesIdResponse,
  UserConsoleFeedbackCreate,
  UserConsoleFeedbackUpdate,
  UserConsoleNoticeWrite,
} from "@/shared/api/generated";
import { acknowledgementSchema, looseObject, orDefault } from "@/shared/api/loose";

// User console notices, feedback and inquiries, and their administration
// (docs/USER_CONSOLE_DESIGN.md §3.7–3.8). Responses are open objects on the server,
// so these schemas are the contract the screens read them by.

const text = orDefault(z.string(), "");
const count = orDefault(z.number(), 0);
const flag = orDefault(z.boolean(), false);

// ── Shared vocabularies and limits ──────────────────────────────────────────

export const noticeLevels = ["info", "success", "warning", "critical"] as const;
export type NoticeLevel = (typeof noticeLevels)[number];

export const feedbackKinds = ["feedback", "inquiry"] as const;
export type FeedbackKind = (typeof feedbackKinds)[number];

/** Categories the server accepts per kind. */
export const feedbackCategories = {
  feedback: ["ui", "quality", "feature", "other"],
  inquiry: ["account", "key", "billing", "error", "other"],
} as const satisfies Record<FeedbackKind, readonly string[]>;

export const feedbackStatuses = ["open", "in_progress", "answered", "closed"] as const;
export type FeedbackStatus = (typeof feedbackStatuses)[number];

/** Field lengths the server enforces. */
export const supportLimits = {
  noticeTitle: 120,
  noticeBody: 4000,
  feedbackSubject: 160,
  feedbackMessage: 4000,
  feedbackReply: 4000,
} as const;

// ── Notices (reader) ────────────────────────────────────────────────────────

export const noticeSchema = looseObject({
  id: z.string(),
  title: text,
  /** Plain text. */
  body: text,
  /** One of `noticeLevels`. */
  level: orDefault(z.string(), "info"),
  pinned: flag,
  link_url: text,
  link_label: text,
  published_at: text,
  ends_at: text,
  read: flag,
});
export type Notice = z.output<typeof noticeSchema>;

export const noticesSchema = looseObject({
  rows: orDefault(z.array(noticeSchema), []),
  unread: count,
});
export type Notices = z.output<typeof noticesSchema>;

export const noticesQuerySchema = z.object({ limit: z.number().int().min(1).max(100).optional() }).strict();
export type NoticesQuery = z.input<typeof noticesQuerySchema>;

export const noticeReadSchema = looseObject({ read: orDefault(z.boolean(), true) });

// ── Feedback and inquiries (author) ─────────────────────────────────────────

export const feedbackSchema = looseObject({
  id: z.string(),
  /** One of `feedbackKinds`. */
  kind: text,
  category: text,
  subject: text,
  message: text,
  /** 1–5 for feedback; 0 when not rated. */
  rating: count,
  page: text,
  /** One of `feedbackStatuses`. */
  status: orDefault(z.string(), "open"),
  reply: text,
  replied_at: text,
  created_at: text,
});
export type Feedback = z.output<typeof feedbackSchema>;

export const feedbackListSchema = looseObject({
  rows: orDefault(z.array(feedbackSchema), []),
  count,
});
export type FeedbackList = z.output<typeof feedbackListSchema>;

export const feedbackQuerySchema = z
  .object({
    kind: z.enum(feedbackKinds).optional(),
    limit: z.number().int().min(1).max(200).optional(),
    offset: z.number().int().min(0).optional(),
  })
  .strict();
export type FeedbackQuery = z.input<typeof feedbackQuerySchema>;

/** Body of `POST /me/feedback`. */
export type FeedbackCreate = UserConsoleFeedbackCreate;

// ── Administration ──────────────────────────────────────────────────────────

/** A notice as its editor sees it: the reader's fields plus schedule, audience and state. */
export const adminNoticeSchema = looseObject({
  id: z.string(),
  title: text,
  body: text,
  level: orDefault(z.string(), "info"),
  pinned: flag,
  link_url: text,
  link_label: text,
  starts_at: text,
  ends_at: text,
  /** Empty means every role. */
  audience_roles: orDefault(z.array(z.string()), []),
  enabled: orDefault(z.boolean(), true),
  created_at: text,
  updated_at: text,
  created_by: text,
});
export type AdminNotice = z.output<typeof adminNoticeSchema>;

export const adminNoticesSchema = looseObject({
  rows: orDefault(z.array(adminNoticeSchema), []),
  count,
});
export type AdminNotices = z.output<typeof adminNoticesSchema>;

/** Body of `POST /admin/notices` and `PUT /admin/notices/{id}`. */
export type NoticeWrite = UserConsoleNoticeWrite;

/** A feedback or inquiry with its author, as an administrator sees it. */
export const adminFeedbackSchema = feedbackSchema.extend({
  user_id: text,
  user_email: text,
  replied_by: text,
});
export type AdminFeedback = z.output<typeof adminFeedbackSchema>;

export const adminFeedbackListSchema = looseObject({
  rows: orDefault(z.array(adminFeedbackSchema), []),
  count,
});
export type AdminFeedbackList = z.output<typeof adminFeedbackListSchema>;

export const adminFeedbackQuerySchema = z
  .object({
    kind: z.enum(feedbackKinds).optional(),
    status: z.enum(feedbackStatuses).optional(),
    q: z.string().max(200).optional(),
    limit: z.number().int().min(1).max(200).optional(),
    offset: z.number().int().min(0).optional(),
  })
  .strict();
export type AdminFeedbackQuery = z.input<typeof adminFeedbackQuerySchema>;

/** Counts per kind and status. */
export const adminFeedbackSummarySchema = looseObject({
  rows: orDefault(z.array(looseObject({ kind: text, status: text, count })), []),
  total: count,
});
export type AdminFeedbackSummary = z.output<typeof adminFeedbackSummarySchema>;

/** Body of `PATCH /admin/feedback/{id}`: `{ status?, reply? }`. */
export type FeedbackUpdate = UserConsoleFeedbackUpdate;

// ── Endpoints ───────────────────────────────────────────────────────────────

export const consoleSupportEndpoints = {
  notices: operation<WithQuery<GetMeNoticesData, NoticesQuery>, GetMeNoticesResponse>()(
    "GET",
    "/me/notices",
    noticesSchema,
    noticesQuerySchema,
  ),
  /** Bind `{id}` with `withPathParams`. */
  noticeRead: operation<PostMeNoticesIdReadData, PostMeNoticesIdReadResponse>()(
    "POST",
    "/me/notices/{id}/read",
    noticeReadSchema,
  ),
  feedback: operation<WithQuery<GetMeFeedbackData, FeedbackQuery>, GetMeFeedbackResponse>()(
    "GET",
    "/me/feedback",
    feedbackListSchema,
    feedbackQuerySchema,
  ),
  /** Answers 201 with the stored row; 429 after 10 submissions in one hour. */
  feedbackCreate: operation<PostMeFeedbackData, PostMeFeedbackResponse>()(
    "POST",
    "/me/feedback",
    feedbackSchema,
  ),
  admin: {
    notices: operation<GetAdminNoticesData, GetAdminNoticesResponse>()(
      "GET",
      "/admin/notices",
      adminNoticesSchema,
    ),
    noticeCreate: operation<PostAdminNoticesData, PostAdminNoticesResponse>()(
      "POST",
      "/admin/notices",
      adminNoticeSchema,
    ),
    /** Bind `{id}` with `withPathParams`. */
    noticeUpdate: operation<PutAdminNoticesIdData, PutAdminNoticesIdResponse>()(
      "PUT",
      "/admin/notices/{id}",
      adminNoticeSchema,
    ),
    /** Bind `{id}` with `withPathParams`. */
    noticeDelete: operation<DeleteAdminNoticesIdData, DeleteAdminNoticesIdResponse>()(
      "DELETE",
      "/admin/notices/{id}",
      acknowledgementSchema,
    ),
    feedback: operation<WithQuery<GetAdminFeedbackData, AdminFeedbackQuery>, GetAdminFeedbackResponse>()(
      "GET",
      "/admin/feedback",
      adminFeedbackListSchema,
      adminFeedbackQuerySchema,
    ),
    feedbackSummary: operation<GetAdminFeedbackSummaryData, GetAdminFeedbackSummaryResponse>()(
      "GET",
      "/admin/feedback/summary",
      adminFeedbackSummarySchema,
    ),
    /** Bind `{id}` with `withPathParams`. */
    feedbackUpdate: operation<PatchAdminFeedbackIdData, PatchAdminFeedbackIdResponse>()(
      "PATCH",
      "/admin/feedback/{id}",
      adminFeedbackSchema,
    ),
  },
} as const;
