import type { ReactNode } from "react";

import { isAppError } from "@/shared/api/error";
import { Button } from "@/shared/components/ui/Button";
import { InlineNotice } from "@/shared/components/ui/InlineNotice";
import { useT } from "@/shared/i18n";

import { consoleErrorMessage } from "./console-errors";

interface QueryLike<Data> {
  data: Data | undefined;
  error: unknown;
  isError: boolean;
  isPending: boolean;
  isFetching: boolean;
  isPlaceholderData?: boolean;
  refetch: () => unknown;
}

interface ConsoleQueryProps<Data> {
  query: QueryLike<Data>;
  /** Names what is loading, e.g. "사용량". */
  label: string;
  isEmpty?: (data: Data) => boolean;
  /** Shown instead of the content when `isEmpty` is true. */
  empty?: ReactNode;
  children: (data: Data) => ReactNode;
}

/**
 * The four states of one read, each looking different: a skeleton on first load,
 * an alert with a retry when it failed with nothing to show, the last good result
 * under a warning when a refresh failed, and the caller's empty state.
 */
export function ConsoleQuery<Data>({
  query,
  label,
  isEmpty,
  empty,
  children,
}: ConsoleQueryProps<Data>): React.JSX.Element {
  const t = useT();
  const { data } = query;
  const requestId = isAppError(query.error) ? query.error.requestId : undefined;
  const retry = (
    <Button size="small" onClick={() => void query.refetch()} disabled={query.isFetching}>
      {t("다시 시도", "Retry")}
    </Button>
  );
  return (
    <div
      className="console-query"
      aria-busy={query.isFetching || undefined}
      data-refreshing={(query.isFetching && query.isPlaceholderData) || undefined}
    >
      {query.isError ? (
        data === undefined ? (
          <InlineNotice
            tone="danger"
            title={t(`${label} 조회에 실패했습니다.`, `Could not load ${label}.`)}
            actions={retry}
          >
            {consoleErrorMessage(query.error, t)}
            {requestId ? (
              <span className="request-id">
                {" "}
                {t("요청 ID", "Request ID")}: {requestId}
              </span>
            ) : null}
          </InlineNotice>
        ) : (
          <InlineNotice
            tone="warning"
            title={t("최신 정보를 불러오지 못했습니다.", "Could not refresh.")}
            actions={retry}
          >
            {t(
              "아래는 마지막으로 정상 조회한 결과입니다.",
              "The result below is the last one that loaded successfully.",
            )}{" "}
            {consoleErrorMessage(query.error, t)}
          </InlineNotice>
        )
      ) : null}
      {data !== undefined ? (
        isEmpty?.(data) ? (
          empty
        ) : (
          children(data)
        )
      ) : query.isPending && !query.isError ? (
        <div className="console-skeleton" role="status">
          <span className="skeleton skeleton-title" />
          <span className="skeleton skeleton-line" />
          <span className="skeleton skeleton-line" />
          <span className="sr-only">{t(`${label} 불러오는 중입니다.`, `Loading ${label}…`)}</span>
        </div>
      ) : null}
    </div>
  );
}
