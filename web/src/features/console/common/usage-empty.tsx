import { Link } from "react-router";

import { ConsoleEmpty } from "@/features/console/common/ConsoleEmpty";
import { InlineNotice } from "@/shared/components/ui/InlineNotice";
import { useT } from "@/shared/i18n";

import { useConsolePath } from "./use-console-path";

/** Shown above the numbers of a user who has no API key: zeros there mean "not started". */
export function NoKeysNotice(): React.JSX.Element {
  const t = useT();
  const keys = useConsolePath()("my.keys");
  return (
    <InlineNotice
      tone="info"
      title={t("아직 API 키가 없습니다.", "You have no API key yet.")}
      actions={
        keys ? (
          <Link className="button button-secondary button-small" to={keys}>
            {t("API 키 만들기", "Create an API key")}
          </Link>
        ) : undefined
      }
    >
      {t(
        "키를 만들고 요청을 보내면 이 화면에 기록이 나타납니다.",
        "Create a key and send a request to see it recorded here.",
      )}
    </InlineNotice>
  );
}

/** The period has no request: say so, and say what would change it. */
export function NoUsage({ filtered }: { filtered: boolean }): React.JSX.Element {
  const t = useT();
  return (
    <ConsoleEmpty
      title={t("이 기간에 보낸 요청이 없습니다", "No requests in this period")}
      description={
        filtered
          ? t(
              "모델·키 필터를 지우거나 기간을 넓혀 보세요.",
              "Clear the model and key filters, or widen the period.",
            )
          : t(
              "기간을 넓히거나, 요청을 보낸 뒤 다시 확인하세요.",
              "Widen the period, or check again after sending a request.",
            )
      }
    />
  );
}
