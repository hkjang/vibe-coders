import type { NoticeLevel } from "@/shared/api/domains/console-support";
import type { Translate } from "@/shared/i18n";

export type NoticeTone = "danger" | "info" | "success" | "warning";

const tones: Readonly<Record<NoticeLevel, NoticeTone>> = {
  info: "info",
  success: "success",
  warning: "warning",
  critical: "danger",
};

/** Unknown levels read as plain information rather than as an alarm. */
export function noticeLevelOf(level: string): NoticeLevel {
  return level in tones ? (level as NoticeLevel) : "info";
}

export function noticeTone(level: string): NoticeTone {
  return tones[noticeLevelOf(level)];
}

export function noticeLevelLabel(level: string, t: Translate): string {
  switch (noticeLevelOf(level)) {
    case "success":
      return t("완료", "Resolved");
    case "warning":
      return t("주의", "Warning");
    case "critical":
      return t("긴급", "Critical");
    default:
      return t("안내", "Info");
  }
}

export type NoticeLink = { kind: "internal"; to: string } | { kind: "external"; href: string };

/**
 * The one link a notice may carry. Only a path inside this console (`/app/...`) or an
 * absolute http(s) URL is accepted; anything else (`javascript:`, `//host`, `data:`)
 * yields no link at all.
 */
export function safeNoticeLink(url: string): NoticeLink | undefined {
  const value = url.trim();
  if (value === "" || /[\\\s\p{C}]/u.test(value)) return undefined;
  if (value.startsWith("/app/") && !value.startsWith("/app//")) {
    // The router is mounted at `/app`, so its paths start after that prefix.
    return { kind: "internal", to: value.slice("/app".length) };
  }
  if (!/^https?:\/\//iu.test(value)) return undefined;
  try {
    const parsed = new URL(value);
    if (parsed.protocol !== "http:" && parsed.protocol !== "https:") return undefined;
    if (parsed.username !== "" || parsed.password !== "") return undefined;
    return { kind: "external", href: parsed.href };
  } catch {
    return undefined;
  }
}
