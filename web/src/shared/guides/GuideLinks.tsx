import { Download, ExternalLink, FileText } from "lucide-react";

import { useT } from "@/shared/i18n";
import { cn } from "@/shared/utils/cn";

import { consoleGuides } from "./guides";
import "./guide-links.css";

/**
 * The console's PDF guides (user, administrator, API key issuance): each opens in a new
 * tab or downloads. Plain links, so they work before sign-in and never pass through the
 * router.
 */
export function GuideLinks({
  className,
  compact = false,
  includeAdmin = false,
}: {
  className?: string;
  /** The header menu's form; the login screen shows a short explanation too. */
  compact?: boolean;
  /** Offer the administrator guide as well. */
  includeAdmin?: boolean;
}): React.JSX.Element {
  const t = useT();
  return (
    <div className={cn("guide-links", compact && "guide-links-compact", className)}>
      {compact ? (
        <span className="guide-links-label">{t("가이드 (PDF)", "Guides (PDF)")}</span>
      ) : (
        <p className="guide-links-intro">
          <FileText aria-hidden="true" />
          {t(
            "처음이라면 사용자 가이드와 API 키 발급 가이드(PDF)를 먼저 읽어 보세요. 로그인하지 않아도 열 수 있습니다.",
            "New here? Read the user guide and the API key issuance guide (PDF) first. They open without signing in.",
          )}
        </p>
      )}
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
    </div>
  );
}
