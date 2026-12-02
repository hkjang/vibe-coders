import { useEffect, useRef, type ReactNode } from "react";

import { MeConsoleContext } from "@/features/access/me/me-console-context";
import { Button } from "@/shared/components/ui/Button";
import { useFeatureReadOwner } from "@/shared/hooks/use-feature-read-owner";
import { useT } from "@/shared/i18n";

import { ConsoleReadContext } from "./console-read";
import "./console.css";

interface ConsolePageProps {
  /** The registered screen, e.g. `my.usage`; its reads live and die with this screen. */
  featureId: string;
  title: ReactNode;
  description?: ReactNode;
  /** Right-aligned controls of the heading: period, export. */
  actions?: ReactNode;
  children: ReactNode;
}

/**
 * The frame of every user console screen: heading, optional controls, and the read
 * boundary. The boundary needs no admin scope — these screens read only the
 * caller's own data — and it drops everything it loaded when the session changes.
 */
export function ConsolePage({
  featureId,
  title,
  description,
  actions,
  children,
}: ConsolePageProps): React.JSX.Element {
  return (
    <div className="page-stack console-page">
      <header className="console-page-header">
        <div className="console-page-heading">
          <h1>{title}</h1>
          {description ? <p>{description}</p> : null}
        </div>
        {actions ? <div className="console-page-actions">{actions}</div> : null}
      </header>
      <ConsoleBoundary featureId={featureId}>{children}</ConsoleBoundary>
    </div>
  );
}

function ConsoleBoundary({ featureId, children }: { featureId: string; children: ReactNode }) {
  const t = useT();
  const owner = useFeatureReadOwner(featureId, "console-read", [], null);
  const notice = useRef<HTMLDivElement>(null);
  const denied = !owner.readable || owner.denied;
  useEffect(() => {
    if (denied) notice.current?.focus();
  }, [denied]);
  if (denied)
    return (
      <div ref={notice} role="alert" tabIndex={-1} className="console-denied">
        <h2>{t("내 데이터를 볼 수 없습니다.", "Your data is not available.")}</h2>
        <p>
          {t(
            "로그인 상태와 이 화면의 접근 설정을 확인하세요. 이전 계정의 데이터는 표시하지 않습니다.",
            "Check that you are signed in and that this screen is enabled for you. Data of a previous account is never shown.",
          )}
        </p>
        {owner.readable ? <Button onClick={owner.restart}>{t("다시 조회", "Try again")}</Button> : null}
      </div>
    );
  return (
    <ConsoleReadContext.Provider key={owner.id} value={{ featureId, owner }}>
      {/* The request receipt sheet of the personal console reads through this boundary too. */}
      <MeConsoleContext.Provider value={owner}>{children}</MeConsoleContext.Provider>
    </ConsoleReadContext.Provider>
  );
}
