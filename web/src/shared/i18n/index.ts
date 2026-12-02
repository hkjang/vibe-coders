import { useCallback, useEffect } from "react";

import { usePreferences, type LanguagePreference } from "@/shared/stores/preferences";

// Two languages, written side by side where the text is used: `t("대시보드", "Dashboard")`.
// A screen that has not been translated simply never calls `t`, so it stays Korean
// instead of showing a missing-key placeholder, and no shared dictionary file has to
// be edited by every feature.

export type Translate = (ko: string, en: string) => string;

const locales: Readonly<Record<LanguagePreference, string>> = { ko: "ko-KR", en: "en-US" };
const timeZone = "Asia/Seoul";

export function useLanguage(): LanguagePreference {
  return usePreferences((state) => state.language);
}

export function useT(): Translate {
  const language = useLanguage();
  return useCallback((ko: string, en: string) => (language === "en" ? en : ko), [language]);
}

/** Keeps `<html lang>` in step with the chosen language. Mounted once by the shell. */
export function useDocumentLanguage(): void {
  const language = useLanguage();
  useEffect(() => {
    document.documentElement.lang = language;
  }, [language]);
}

export interface LocaleFormat {
  readonly locale: string;
  number: (value: number | null | undefined, digits?: number) => string;
  /** 47_900 → "47.9K" (en) / "4.8만" (ko). */
  compact: (value: number | null | undefined) => string;
  krw: (value: number | null | undefined) => string;
  percent: (ratio: number | null | undefined, digits?: number) => string;
  date: (value: string | number | Date | null | undefined) => string;
  dateTime: (value: string | number | Date | null | undefined) => string;
}

const dash = "—";

function finite(value: number | null | undefined): value is number {
  return value !== null && value !== undefined && Number.isFinite(value);
}

function toDate(value: string | number | Date | null | undefined): Date | null {
  if (value === null || value === undefined || value === "") return null;
  const date = value instanceof Date ? value : new Date(value);
  return Number.isNaN(date.getTime()) ? null : date;
}

export function localeFormat(language: LanguagePreference): LocaleFormat {
  const locale = locales[language];
  return {
    locale,
    number: (value, digits = 0) =>
      finite(value) ? new Intl.NumberFormat(locale, { maximumFractionDigits: digits }).format(value) : dash,
    compact: (value) =>
      finite(value)
        ? new Intl.NumberFormat(locale, { notation: "compact", maximumFractionDigits: 1 }).format(value)
        : dash,
    krw: (value) =>
      finite(value)
        ? `₩${new Intl.NumberFormat(locale, { maximumFractionDigits: Math.abs(value) < 100 ? 2 : 0 }).format(value)}`
        : dash,
    percent: (ratio, digits = 1) => (finite(ratio) ? `${(ratio * 100).toFixed(digits)}%` : dash),
    date: (value) => {
      const date = toDate(value);
      return date
        ? new Intl.DateTimeFormat(locale, {
            timeZone,
            year: "numeric",
            month: "short",
            day: "numeric",
          }).format(date)
        : dash;
    },
    dateTime: (value) => {
      const date = toDate(value);
      return date
        ? new Intl.DateTimeFormat(locale, {
            timeZone,
            month: "short",
            day: "numeric",
            hour: "2-digit",
            minute: "2-digit",
            second: "2-digit",
            hour12: false,
          }).format(date)
        : dash;
    },
  };
}

export function useLocaleFormat(): LocaleFormat {
  return localeFormat(useLanguage());
}
