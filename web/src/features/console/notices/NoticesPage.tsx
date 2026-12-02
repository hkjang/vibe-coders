import { ArrowLeft, ExternalLink, Megaphone, Pin, RefreshCw } from "lucide-react";
import { useEffect, useRef } from "react";
import { Link } from "react-router";

import { QueryFailure } from "@/features/console/docs/QueryFailure";
import type { Notice } from "@/shared/api/domains/console-support";
import { PageHeader } from "@/shared/components/page/PageHeader";
import { LoadingState } from "@/shared/components/state/PageStates";
import { Badge } from "@/shared/components/ui/Badge";
import { Button } from "@/shared/components/ui/Button";
import { EmptyState } from "@/shared/components/ui/EmptyState";
import { useSearchState } from "@/shared/hooks/use-search-state";
import { useLocaleFormat, useT } from "@/shared/i18n";
import { cn } from "@/shared/utils/cn";

import { noticeLevelLabel, noticeTone, safeNoticeLink } from "./notice-model";
import { useMarkNoticeRead, useNoticesQuery } from "./notice-queries";
import "./notices.css";

const listLimit = 100;

export function NoticesPage(): React.JSX.Element {
  const t = useT();
  const format = useLocaleFormat();
  const [params, update] = useSearchState();
  const notices = useNoticesQuery(listLimit);
  const markRead = useMarkNoticeRead();
  const rows = notices.data?.rows ?? [];
  const selectedId = params.get("notice") ?? "";
  const selected = rows.find((row) => row.id === selectedId);
  const unread = notices.data?.unread ?? 0;
  const detailHeading = useRef<HTMLHeadingElement>(null);
  const openedFrom = useRef<HTMLElement | null>(null);

  // Opening a notice, by a click or by a link that names it, is what reads it.
  // One attempt per notice: a failed mark must not loop.
  const attempted = useRef(new Set<string>());
  const { mutate } = markRead;
  const unreadSelection = selected && !selected.read ? selected.id : "";
  useEffect(() => {
    if (!unreadSelection || attempted.current.has(unreadSelection)) return;
    attempted.current.add(unreadSelection);
    mutate(unreadSelection);
  }, [mutate, unreadSelection]);

  const open = (id: string, trigger: HTMLElement): void => {
    openedFrom.current = trigger;
    update({ notice: id }, { replace: false });
    // On a narrow screen the detail replaces the list, so move focus with it.
    window.requestAnimationFrame(() => detailHeading.current?.focus());
  };
  const close = (): void => {
    update({ notice: undefined });
    const trigger = openedFrom.current;
    window.requestAnimationFrame(() => {
      if (trigger?.isConnected) trigger.focus();
    });
  };

  return (
    <div className="page-stack">
      <PageHeader
        showStatus={false}
        title={t("공지", "Notices")}
        description={t(
          "운영자가 알리는 점검, 변경, 장애 소식입니다. 열어 본 공지는 읽음으로 표시됩니다.",
          "Maintenance, changes and incidents announced by the operators. A notice you open is marked as read.",
        )}
        status="preview"
        actions={
          <>
            {unread > 0 ? (
              <Badge tone="info">
                {t(`읽지 않음 ${format.number(unread)}`, `${format.number(unread)} unread`)}
              </Badge>
            ) : null}
            <Button onClick={() => void notices.refetch()} disabled={notices.isFetching}>
              <RefreshCw aria-hidden="true" /> {t("새로고침", "Refresh")}
            </Button>
          </>
        }
      />

      {notices.isError ? (
        <QueryFailure
          error={notices.error}
          hasData={Boolean(notices.data)}
          title={t("공지를 불러오지 못했습니다.", "Notices could not be loaded.")}
          onRetry={() => void notices.refetch()}
        />
      ) : null}

      {notices.isPending ? (
        <LoadingState label={t("공지를 불러오는 중입니다.", "Loading notices.")} />
      ) : notices.data && rows.length === 0 ? (
        <EmptyState
          icon={<Megaphone aria-hidden="true" />}
          title={t("공지가 없습니다.", "There are no notices.")}
          description={t(
            "새 공지가 올라오면 여기와 화면 맨 위 띠에서 알려 드립니다.",
            "New notices will appear here and in the band at the top of the screen.",
          )}
        />
      ) : notices.data ? (
        <div className="notices-layout" data-open={selectedId ? "true" : "false"}>
          <nav className="notices-list" aria-label={t("공지 목록", "Notice list")}>
            <ul>
              {rows.map((row) => (
                <li key={row.id}>
                  <button
                    type="button"
                    className={cn("notices-item", row.id === selectedId && "notices-item-selected")}
                    aria-current={row.id === selectedId ? "true" : undefined}
                    onClick={(event) => open(row.id, event.currentTarget)}
                  >
                    <span className="notices-item-meta">
                      <Badge tone={noticeTone(row.level)}>{noticeLevelLabel(row.level, t)}</Badge>
                      {row.pinned ? (
                        <span className="notices-pin">
                          <Pin aria-hidden="true" />
                          {t("고정", "Pinned")}
                        </span>
                      ) : null}
                      <time dateTime={row.published_at}>{format.date(row.published_at)}</time>
                    </span>
                    <span className="notices-item-title">
                      {row.read ? null : (
                        <span className="notices-dot" role="img" aria-label={t("읽지 않음", "Unread")} />
                      )}
                      <span>{row.title}</span>
                    </span>
                  </button>
                </li>
              ))}
            </ul>
          </nav>

          <section className="notices-detail" aria-label={t("공지 내용", "Notice")}>
            {selected ? (
              <NoticeDetail notice={selected} headingRef={detailHeading} onBack={close} />
            ) : selectedId ? (
              <EmptyState
                title={t("공지를 찾을 수 없습니다.", "This notice was not found.")}
                description={t(
                  "게시 기간이 끝났거나 삭제된 공지입니다.",
                  "It has passed its publishing period or was removed.",
                )}
                actions={<Button onClick={close}>{t("목록으로", "Back to the list")}</Button>}
              />
            ) : (
              <EmptyState
                icon={<Megaphone aria-hidden="true" />}
                title={t("공지를 선택하세요.", "Select a notice.")}
                description={t(
                  "목록에서 고르면 내용이 여기에 보입니다.",
                  "Pick one from the list to read it here.",
                )}
              />
            )}
          </section>
        </div>
      ) : null}
    </div>
  );
}

function NoticeDetail({
  headingRef,
  notice,
  onBack,
}: {
  headingRef: React.Ref<HTMLHeadingElement>;
  notice: Notice;
  onBack: () => void;
}): React.JSX.Element {
  const t = useT();
  const format = useLocaleFormat();
  const link = notice.link_url ? safeNoticeLink(notice.link_url) : undefined;
  const linkLabel = notice.link_label.trim() || t("자세히 보기", "Learn more");
  return (
    <article className="notices-article">
      <Button className="notices-back" variant="ghost" size="small" onClick={onBack}>
        <ArrowLeft aria-hidden="true" /> {t("목록으로", "Back to the list")}
      </Button>
      <header>
        <p className="notices-item-meta">
          <Badge tone={noticeTone(notice.level)}>{noticeLevelLabel(notice.level, t)}</Badge>
          {notice.pinned ? (
            <span className="notices-pin">
              <Pin aria-hidden="true" />
              {t("고정", "Pinned")}
            </span>
          ) : null}
          <time dateTime={notice.published_at}>{format.dateTime(notice.published_at)}</time>
        </p>
        <h2 ref={headingRef} tabIndex={-1}>
          {notice.title}
        </h2>
      </header>
      {/* Plain text: line breaks are kept by CSS and nothing in the body becomes a link. */}
      <p className="notices-body">{notice.body}</p>
      {link ? (
        <p className="notices-link">
          {link.kind === "internal" ? (
            <Link className="button button-secondary button-default" to={link.to}>
              {linkLabel}
            </Link>
          ) : (
            <a
              className="button button-secondary button-default"
              href={link.href}
              target="_blank"
              rel="noopener noreferrer"
            >
              {linkLabel} <ExternalLink aria-hidden="true" />
              <span className="sr-only">{t("새 탭에서 열림", "opens in a new tab")}</span>
            </a>
          )}
        </p>
      ) : null}
      {notice.ends_at ? (
        <p className="notices-ends">
          {t("게시 종료", "Shown until")}{" "}
          <time dateTime={notice.ends_at}>{format.dateTime(notice.ends_at)}</time>
        </p>
      ) : null}
    </article>
  );
}
