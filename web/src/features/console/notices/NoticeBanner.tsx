import { useState } from "react";

import { NoticeBand } from "./NoticeBand";
import { useMarkNoticeRead, useNoticesAvailable, useNoticesQuery } from "./notice-queries";

const bannerStaleTime = 10 * 60_000;

/**
 * Slim band above every screen for the newest pinned notice the user has not read.
 * It asks once, keeps the answer for ten minutes and never polls; while loading, on
 * an error, or with nothing to show it renders nothing. Dismissing marks it read.
 */
export function NoticeBanner(): React.JSX.Element | null {
  const available = useNoticesAvailable();
  const notices = useNoticesQuery(5, {
    enabled: available,
    staleTime: bannerStaleTime,
    refetchOnWindowFocus: false,
  });
  const markRead = useMarkNoticeRead();
  // Closing hides the band at once, even if marking it read fails or is slow.
  const [dismissed, setDismissed] = useState<ReadonlySet<string>>(new Set());
  if (!available || !notices.data) return null;
  const notice = notices.data.rows
    .filter((row) => row.pinned && !row.read && !dismissed.has(row.id))
    .sort((a, b) => b.published_at.localeCompare(a.published_at))[0];
  if (!notice) return null;
  return (
    <NoticeBand
      title={notice.title}
      level={notice.level}
      linkUrl={notice.link_url}
      linkLabel={notice.link_label}
      onDismiss={() => {
        setDismissed((previous) => new Set([...previous, notice.id]));
        markRead.mutate(notice.id);
      }}
    />
  );
}

export default NoticeBanner;
