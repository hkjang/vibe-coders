import type { LocaleFormat, Translate } from "@/shared/i18n";

export const dash = "—";
const timeZone = "Asia/Seoul";

/** `(current - previous) / previous`; `null` when there is nothing to compare with. */
export function changeRatio(current: number, previous: number): number | null {
  if (!Number.isFinite(current) || !Number.isFinite(previous) || previous <= 0) return null;
  return (current - previous) / previous;
}

/** "▲ 12.3%" / "▼ 4.0%" / "변화 없음"; "—" when the previous period was empty. */
export function formatChange(ratio: number | null, t: Translate): string {
  if (ratio === null) return dash;
  if (Math.abs(ratio) < 0.0005) return t("변화 없음", "No change");
  return `${ratio > 0 ? "▲" : "▼"} ${(Math.abs(ratio) * 100).toFixed(1)}%`;
}

/** The hint under a stat: the change and what it is measured against. */
export function changeHint(current: number, previous: number, t: Translate): string {
  const ratio = changeRatio(current, previous);
  if (ratio === null) return t("이전 기간 데이터 없음", "No data in the previous period");
  return `${formatChange(ratio, t)} · ${t("이전 기간 대비", "vs previous period")}`;
}

/** 420 → "420ms", 1830 → "1.83s"; 0 or unknown → "—". */
export function formatLatency(ms: number | null | undefined): string {
  if (ms === null || ms === undefined || !Number.isFinite(ms) || ms <= 0) return dash;
  return ms < 1_000 ? `${Math.round(ms)}ms` : `${(ms / 1_000).toFixed(2)}s`;
}

/** 1048576 → "1 MB". */
export function formatBytes(bytes: number, format: LocaleFormat): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return dash;
  const units = ["B", "KB", "MB", "GB"];
  let value = bytes;
  let unit = 0;
  while (value >= 1024 && unit < units.length - 1) {
    value /= 1024;
    unit += 1;
  }
  return `${format.number(value, value >= 10 || unit === 0 ? 0 : 1)} ${units[unit]}`;
}

/** A limit where 0 means "not limited". */
export function formatLimit(value: number, format: LocaleFormat, t: Translate): string {
  return value > 0 ? format.number(value) : t("제한 없음", "Unlimited");
}

function seoulParts(value: string): Record<string, string> | undefined {
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return undefined;
  const formatted = new Intl.DateTimeFormat("en-US", {
    timeZone,
    month: "numeric",
    day: "numeric",
    hour: "2-digit",
    hourCycle: "h23",
  }).formatToParts(date);
  return Object.fromEntries(formatted.map((part) => [part.type, part.value]));
}

/** "2026-11-03" → "11/3": the x axis of a daily chart. The day is already a Seoul date. */
export function shortDay(day: string): string {
  const match = /^\d{4}-(\d{2})-(\d{2})$/u.exec(day);
  return match ? `${Number(match[1])}/${Number(match[2])}` : day || dash;
}

/** An hour bucket → "12/2 09시" (ko) / "12/2 09:00" (en), in Seoul time. */
export function shortHour(hour: string, t: Translate): string {
  const parts = seoulParts(hour);
  if (!parts) return hour || dash;
  const day = `${parts.month}/${parts.day}`;
  return t(`${day} ${parts.hour}시`, `${day} ${parts.hour}:00`);
}

/** The name to greet the user by: their name, else the local part of their e-mail. */
export function displayName(user: { name?: string | null; email?: string | null } | undefined): string {
  const name = user?.name?.trim();
  if (name) return name;
  const local = user?.email?.split("@", 1)[0]?.trim();
  return local ?? "";
}

/** "₩2,500 / ₩10,000" per one million tokens. */
export function formatUnitPrice(value: number, format: LocaleFormat): string {
  return format.krw(value);
}

/** Share of a total as a ratio; 0 when the total is empty. */
export function shareOf(value: number, total: number): number {
  return total > 0 ? value / total : 0;
}

export type MeterTone = "default" | "warning" | "danger";

/** Tone of a used/limit ratio: warning from 80%, danger at the limit. */
export function meterTone(ratio: number): MeterTone {
  if (ratio >= 1) return "danger";
  return ratio >= 0.8 ? "warning" : "default";
}
