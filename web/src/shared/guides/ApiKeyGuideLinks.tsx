import { Download, ExternalLink, FileText } from "lucide-react";

import { useT } from "@/shared/i18n";
import { cn } from "@/shared/utils/cn";

import { apiKeyGuideFileName, apiKeyGuideUrl } from "./api-key-guide";
import "./api-key-guide.css";

/**
 * "API 키 발급 가이드" (PDF): opens in a new tab, or downloads. Plain links, so they work
 * before sign-in and never pass through the router.
 */
export function ApiKeyGuideLinks({
  className,
  compact = false,
}: {
  className?: string;
  /** The header menu's one-line form; the login screen shows a short explanation too. */
  compact?: boolean;
}): React.JSX.Element {
  const t = useT();
  const title = t("API 키 발급 가이드", "API key issuance guide");
  return (
    <div className={cn("api-key-guide", compact && "api-key-guide-compact", className)}>
      {compact ? null : (
        <p className="api-key-guide-intro">
          <FileText aria-hidden="true" />
          {t(
            "처음 API 키를 받는다면 발급 가이드(PDF)를 먼저 읽어 보세요. 로그인하지 않아도 열 수 있습니다.",
            "New to API keys? Read the issuance guide (PDF) first. It opens without signing in.",
          )}
        </p>
      )}
      <div className="api-key-guide-actions">
        <a
          className="button button-secondary button-default"
          href={apiKeyGuideUrl}
          target="_blank"
          rel="noopener noreferrer"
          aria-label={t(`${title} 열기 (PDF, 새 탭)`, `Open the ${title} (PDF, new tab)`)}
        >
          {title} <ExternalLink aria-hidden="true" />
        </a>
        <a
          className="button button-ghost button-default"
          href={apiKeyGuideUrl}
          download={apiKeyGuideFileName}
          aria-label={t(`${title} 내려받기 (PDF)`, `Download the ${title} (PDF)`)}
        >
          <Download aria-hidden="true" /> {t("내려받기", "Download")}
        </a>
      </div>
    </div>
  );
}
