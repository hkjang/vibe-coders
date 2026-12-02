import { Check, Copy } from "lucide-react";
import { useEffect, useState } from "react";

import { Button } from "@/shared/components/ui/Button";
import { useT } from "@/shared/i18n";
import "./code-snippet.css";

interface CopyTextButtonProps {
  /** Accessible name; says what is copied, e.g. "curl 예제 복사". */
  label: string;
  value: string;
  /** Icon only; the label stays as the accessible name. */
  compact?: boolean;
}

/** Copy button in the user's language; the shared one speaks Korean only. */
export function CopyTextButton({ compact = false, label, value }: CopyTextButtonProps): React.JSX.Element {
  const t = useT();
  const [copied, setCopied] = useState(false);
  useEffect(() => {
    if (!copied) return undefined;
    const timer = window.setTimeout(() => setCopied(false), 1_500);
    return () => window.clearTimeout(timer);
  }, [copied]);
  return (
    <Button
      size={compact ? "icon" : "small"}
      variant="ghost"
      aria-label={label}
      title={compact ? label : undefined}
      onClick={() => {
        void navigator.clipboard
          ?.writeText(value)
          .then(() => setCopied(true))
          .catch(() => setCopied(false));
      }}
    >
      {copied ? <Check aria-hidden="true" /> : <Copy aria-hidden="true" />}
      {compact ? null : copied ? t("복사됨", "Copied") : t("복사", "Copy")}
      {compact && copied ? (
        <span className="sr-only" role="status">
          {t("복사됨", "Copied")}
        </span>
      ) : null}
    </Button>
  );
}

interface CodeSnippetProps {
  code: string;
  /** Short caption above the block: a language or a file name. */
  caption?: string;
  /** Accessible name of the scroll region and of what the copy button copies. */
  label: string;
}

/** Monospace block with a copy button. The code is rendered as text, never as HTML. */
export function CodeSnippet({ caption, code, label }: CodeSnippetProps): React.JSX.Element {
  const t = useT();
  return (
    <figure className="code-snippet">
      <figcaption className="code-snippet-bar">
        <span className="code-snippet-caption">{caption ?? ""}</span>
        <CopyTextButton label={t(`${label} 복사`, `Copy ${label}`)} value={code} />
      </figcaption>
      <pre tabIndex={0} role="region" aria-label={label}>
        <code>{code}</code>
      </pre>
    </figure>
  );
}
