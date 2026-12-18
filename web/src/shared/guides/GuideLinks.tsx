import { ChevronDown, Download, ExternalLink, FileText } from "lucide-react";

import { useT } from "@/shared/i18n";
import { cn } from "@/shared/utils/cn";

import { consoleGuides } from "./guides";
import "./guide-links.css";

/**
 * The console's PDF guides (user, administrator, API key issuance, usage limits): each opens in a new
 * tab or downloads. Plain links, so they work before sign-in and never pass through the
 * router. In the header menu the list starts folded: its rows would push the menu's
 * sign-out button down into the corner where toasts appear and cover it.
 */
export function GuideLinks({
  className,
  compact = false,
  includeAdmin = false,
}: {
  className?: string;
  /** The header menu's folded form; the login screen shows a short explanation too. */
  compact?: boolean;
  /** Offer the administrator guide as well. */
  includeAdmin?: boolean;
}): React.JSX.Element {
  const t = useT();
  const list = (
    <ul className="guide-links-list">
      {consoleGuides(includeAdmin).map((guide) => {
        const title = t(guide.title.ko, guide.title.en);
        return (
          <li key={guide.id} className="guide-links-actions">
            <a
              className="button button-secondary button-default"
              href={guide.url}
              target="_blank"
              rel="noopener noreferrer"
              aria-label={t(`${title} 열기 (PDF, 새 탭)`, `Open the ${title} (PDF, new tab)`)}
            >
              {title} <ExternalLink aria-hidden="true" />
            </a>
            <a
              className="button button-ghost button-default"
              href={guide.url}
              download={guide.fileName}
              aria-label={t(`${title} 내려받기 (PDF)`, `Download the ${title} (PDF)`)}
            >
              <Download aria-hidden="true" />
              {compact ? null : <span>{t("내려받기", "Download")}</span>}
            </a>
          </li>
        );
      })}
    </ul>
  );
  if (compact) {
    return (
      <details className={cn("guide-links guide-links-compact", className)}>
        <summary className="guide-links-summary">
          {t("가이드 (PDF)", "Guides (PDF)")}
          <ChevronDown aria-hidden="true" />
        </summary>
        {list}
      </details>
    );
  }
  return (
    <div className={cn("guide-links", className)}>
      <p className="guide-links-intro">
        <FileText aria-hidden="true" />
        {t(
          "처음이라면 사용자 가이드와 API 키 발급 가이드(PDF)를 먼저 읽어 보세요. 로그인하지 않아도 열 수 있습니다.",
          "New here? Read the user guide and the API key issuance guide (PDF) first. They open without signing in.",
        )}
      </p>
      {list}
    </div>
  );
}
