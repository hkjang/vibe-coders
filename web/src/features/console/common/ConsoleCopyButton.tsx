import { useEffect, useState } from "react";

import { Button } from "@/shared/components/ui/Button";
import { useT } from "@/shared/i18n";

/** Copies `value`; confirms in the chosen language and stays quiet without clipboard access. */
export function ConsoleCopyButton({ value, label }: { value: string; label?: string }): React.JSX.Element {
  const t = useT();
  const [copied, setCopied] = useState(false);
  useEffect(() => {
    if (!copied) return undefined;
    const timer = window.setTimeout(() => setCopied(false), 1_500);
    return () => window.clearTimeout(timer);
  }, [copied]);
  return (
    <Button
      size="small"
      onClick={() => {
        void navigator.clipboard
          ?.writeText(value)
          .then(() => setCopied(true))
          .catch(() => setCopied(false));
      }}
    >
      <span aria-live="polite">{copied ? t("복사됨", "Copied") : (label ?? t("복사", "Copy"))}</span>
    </Button>
  );
}
