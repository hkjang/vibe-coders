import { Button } from "@/shared/components/ui/Button";
import { InlineNotice } from "@/shared/components/ui/InlineNotice";
import { useT } from "@/shared/i18n";

import { consoleErrorMessage, requestIdOf } from "./console-errors";

interface QueryFailureProps {
  error: unknown;
  /** What could not be loaded, e.g. "공지를 불러오지 못했습니다." */
  title: string;
  /** True when an earlier answer is still on screen. */
  hasData?: boolean;
  onRetry: () => void;
}

/** A failed read in the user's language, with a retry and the request ID. */
export function QueryFailure({
  error,
  hasData = false,
  onRetry,
  title,
}: QueryFailureProps): React.JSX.Element {
  const t = useT();
  const requestId = requestIdOf(error);
  return (
    <InlineNotice
      tone={hasData ? "warning" : "danger"}
      title={title}
      actions={
        <Button size="small" onClick={onRetry}>
          {t("다시 시도", "Try again")}
        </Button>
      }
    >
      {consoleErrorMessage(error, t)}
      {hasData ? ` ${t("마지막으로 확인된 내용을 표시합니다.", "Showing what was loaded last.")}` : null}
      {requestId ? (
        <span className="request-id">
          {" "}
          {t("요청 ID", "Request ID")}: {requestId}
        </span>
      ) : null}
    </InlineNotice>
  );
}
