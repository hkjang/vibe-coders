import type { ReactNode } from "react";

import { MeConsoleContext } from "@/features/access/me/me-console-context";
import { Button } from "@/shared/components/ui/Button";
import { InlineNotice } from "@/shared/components/ui/InlineNotice";
import { useFeatureReadOwner } from "@/shared/hooks/use-feature-read-owner";
import { useT } from "@/shared/i18n";

/**
 * Lets a user console screen run the personal (`/me/*`) queries of the existing
 * "내 홈" screen under its own feature id. Those queries are owned by a read
 * lifetime, so a sign-out or an account switch drops their cached answers.
 */
export function ConsoleReadBoundary({
  children,
  featureId,
  marker,
}: {
  children: ReactNode;
  featureId: string;
  /** Distinguishes this screen's cached reads from other screens'. */
  marker: string;
}): React.JSX.Element {
  const t = useT();
  const owner = useFeatureReadOwner(featureId, marker, [], null);
  if (!owner.readable || owner.denied)
    return (
      <InlineNotice
        tone="warning"
        title={t("내 정보를 조회할 수 없습니다.", "Your account data cannot be read.")}
        actions={
          owner.readable ? (
            <Button size="small" onClick={owner.restart}>
              {t("다시 조회", "Try again")}
            </Button>
          ) : undefined
        }
      >
        {t(
          "로그인 상태와 이 화면의 접근 권한을 확인하세요. 이전 계정의 데이터는 표시하지 않습니다.",
          "Check that you are signed in and may open this screen. Data of a previous account is not shown.",
        )}
      </InlineNotice>
    );
  return (
    <MeConsoleContext.Provider key={owner.id} value={owner}>
      {children}
    </MeConsoleContext.Provider>
  );
}
