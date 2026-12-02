import { CornerDownRight, Inbox, RefreshCw, Star } from "lucide-react";

import { QueryFailure } from "@/features/console/docs/QueryFailure";
import type { Feedback, FeedbackKind } from "@/shared/api/domains/console-support";
import { LoadingState } from "@/shared/components/state/PageStates";
import { Badge } from "@/shared/components/ui/Badge";
import { Button } from "@/shared/components/ui/Button";
import { EmptyState } from "@/shared/components/ui/EmptyState";
import { InlineNotice } from "@/shared/components/ui/InlineNotice";
import { pageFromParam, useSearchState } from "@/shared/hooks/use-search-state";
import { useLocaleFormat, useT } from "@/shared/i18n";

import { feedbackCategoryLabel, feedbackStatusLabel, feedbackStatusTone } from "./support-model";
import { historyPageSize, useMyFeedbackQuery } from "./use-support";

interface SupportHistoryProps {
  kind: FeedbackKind;
  /** A draft is waiting in the write tab. */
  draftKept: boolean;
  onWrite: () => void;
}

/** What the signed-in user sent, newest first, with the operators' status and reply. */
export function SupportHistory({ draftKept, kind, onWrite }: SupportHistoryProps): React.JSX.Element {
  const t = useT();
  const format = useLocaleFormat();
  const [params, update] = useSearchState();
  const page = pageFromParam(params.get("page"));
  const history = useMyFeedbackQuery(kind, page, true);
  const rows = history.data?.rows ?? [];
  const total = history.data?.count ?? 0;
  const pages = Math.max(Math.ceil(total / historyPageSize), 1);
  const isInquiry = kind === "inquiry";
  const setPage = (next: number): void => update({ page: next <= 1 ? undefined : next });

  return (
    <div className="support-history">
      <h2 className="sr-only">
        {isInquiry ? t("문의 내역", "Inquiry history") : t("의견 내역", "Feedback history")}
      </h2>
      <div className="support-history-bar">
        <p>
          {history.data
            ? isInquiry
              ? t(
                  `내 문의 ${format.number(total)}건`,
                  total === 1 ? "1 inquiry" : `${format.number(total)} inquiries`,
                )
              : t(
                  `내 의견 ${format.number(total)}건`,
                  total === 1 ? "1 item sent" : `${format.number(total)} items sent`,
                )
            : " "}
        </p>
        <Button size="small" onClick={() => void history.refetch()} disabled={history.isFetching}>
          <RefreshCw aria-hidden="true" /> {t("새로고침", "Refresh")}
        </Button>
      </div>

      {draftKept ? (
        <InlineNotice
          tone="info"
          actions={
            <Button size="small" onClick={onWrite}>
              {t("이어서 쓰기", "Continue writing")}
            </Button>
          }
        >
          {t("작성 중인 내용이 작성 탭에 그대로 있습니다.", "Your draft is still waiting in the Write tab.")}
        </InlineNotice>
      ) : null}

      {history.isError ? (
        <QueryFailure
          error={history.error}
          hasData={Boolean(history.data)}
          title={t("내역을 불러오지 못했습니다.", "Your history could not be loaded.")}
          onRetry={() => void history.refetch()}
        />
      ) : null}

      {history.isPending ? (
        <LoadingState label={t("내역을 불러오는 중입니다.", "Loading your history.")} />
      ) : history.data && rows.length === 0 ? (
        <EmptyState
          icon={<Inbox aria-hidden="true" />}
          title={
            page > 1
              ? t("이 페이지에는 항목이 없습니다.", "Nothing on this page.")
              : isInquiry
                ? t("보낸 문의가 없습니다.", "You have not sent an inquiry yet.")
                : t("보낸 의견이 없습니다.", "You have not sent feedback yet.")
          }
          description={
            page > 1
              ? undefined
              : isInquiry
                ? t(
                    "문의를 보내면 진행 상태와 답변을 여기서 봅니다.",
                    "Send one and follow its status and reply here.",
                  )
                : t("의견을 보내면 여기에 쌓입니다.", "What you send will be listed here.")
          }
          actions={
            page > 1 ? (
              <Button onClick={() => setPage(1)}>{t("첫 페이지로", "Go to the first page")}</Button>
            ) : (
              <Button variant="primary" onClick={onWrite}>
                {isInquiry ? t("문의 작성", "Write an inquiry") : t("의견 작성", "Write feedback")}
              </Button>
            )
          }
        />
      ) : (
        <ul
          className="support-history-list"
          aria-label={isInquiry ? t("내 문의", "My inquiries") : t("내 의견", "My feedback")}
        >
          {rows.map((row) => (
            <HistoryItem key={row.id} row={row} />
          ))}
        </ul>
      )}

      {history.data && total > historyPageSize ? (
        <nav className="support-pagination" aria-label={t("내역 페이지", "History pages")}>
          <Button size="small" disabled={page <= 1 || history.isFetching} onClick={() => setPage(page - 1)}>
            {t("이전", "Previous")}
          </Button>
          <span aria-live="polite">
            {t(
              `${format.number(page)} / ${format.number(pages)} 페이지`,
              `Page ${format.number(page)} of ${format.number(pages)}`,
            )}
          </span>
          <Button
            size="small"
            disabled={page >= pages || history.isFetching}
            onClick={() => setPage(page + 1)}
          >
            {t("다음", "Next")}
          </Button>
        </nav>
      ) : null}
    </div>
  );
}

function HistoryItem({ row }: { row: Feedback }): React.JSX.Element {
  const t = useT();
  const format = useLocaleFormat();
  return (
    <li className="support-item">
      <div className="support-item-meta">
        <Badge tone={feedbackStatusTone(row.status)}>{feedbackStatusLabel(row.status, t)}</Badge>
        <Badge tone="muted">{feedbackCategoryLabel(row.category, t)}</Badge>
        {row.rating > 0 ? (
          <span className="support-item-rating">
            <Star aria-hidden="true" />
            <span className="sr-only">{t("만족도", "Rating")} </span>
            {String(row.rating)}/5
          </span>
        ) : null}
        <time dateTime={row.created_at}>{format.dateTime(row.created_at)}</time>
      </div>
      {row.subject ? <h3>{row.subject}</h3> : null}
      <p className="support-item-message">{row.message}</p>
      {row.reply ? (
        <div className="support-item-reply">
          <p className="support-item-reply-head">
            <CornerDownRight aria-hidden="true" />
            <strong>{t("운영자 답변", "Reply from the operators")}</strong>
            {row.replied_at ? <time dateTime={row.replied_at}>{format.dateTime(row.replied_at)}</time> : null}
          </p>
          <p className="support-item-message">{row.reply}</p>
        </div>
      ) : null}
    </li>
  );
}
