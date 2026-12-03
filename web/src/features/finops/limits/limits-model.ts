import {
  limitBounds,
  type LimitOwn,
  type LimitQuota,
  type LimitRateOverride,
  type LimitTargetWrite,
} from "@/shared/api/domains/limits-admin";
import { formatKRW, formatNumber } from "@/shared/utils/format";

// The edit form of one user or key, and the same form as a bulk change. A draft holds
// text exactly as typed; validation and conversion to the request body live here so
// the screen, the bulk dialog and the tests share one definition.

export type LimitScope = "user" | "api_key";
export type RateMode = "inherit" | "unlimited" | "value";

export interface RateDraft {
  mode: RateMode;
  value: string;
}

export interface LimitDraft {
  dailyTokens: string;
  dailyKrw: string;
  monthlyTokens: string;
  monthlyKrw: string;
  rpm: RateDraft;
  tpm: RateDraft;
  /** Keys only: the per-request cost ceiling in KRW. */
  budget: string;
  note: string;
}

export type LimitField = keyof Omit<LimitDraft, "rpm" | "tpm"> | "rpm" | "tpm";
export type LimitErrors = Partial<Record<LimitField, string>>;

export const rateModeLabels: Record<RateMode, string> = {
  inherit: "기본값 따름",
  unlimited: "제한 없음",
  value: "값",
};

export const rateSourceLabels: Record<string, string> = {
  default: "기본값",
  user: "사용자",
  api_key: "키",
};

export const periodLabels: Record<string, string> = { daily: "일간", monthly: "월간" };

export const scopeLabels: Record<string, string> = {
  user: "사용자",
  api_key: "키",
  team: "팀",
  global: "전체",
  ip: "IP",
};

const amount = (value: number): string => (value > 0 ? String(value) : "");

function rateDraft(value: number | null | undefined): RateDraft {
  if (value === null || value === undefined) return { mode: "inherit", value: "" };
  if (value === 0) return { mode: "unlimited", value: "" };
  return { mode: "value", value: String(value) };
}

/** The form as the stored settings fill it. */
export function draftFromOwn(own: LimitOwn): LimitDraft {
  const override: LimitRateOverride | null = own.rate_override;
  return {
    dailyTokens: amount(own.daily?.limit_tokens ?? 0),
    dailyKrw: amount(own.daily?.limit_krw ?? 0),
    monthlyTokens: amount(own.monthly?.limit_tokens ?? 0),
    monthlyKrw: amount(own.monthly?.limit_krw ?? 0),
    rpm: rateDraft(override?.rpm),
    tpm: rateDraft(override?.tpm),
    budget: amount(own.budget_limit_krw ?? 0),
    note: override?.note ?? "",
  };
}

export const emptyDraft: LimitDraft = draftFromOwn({
  daily: null,
  monthly: null,
  rate_override: null,
  budget_limit_krw: null,
});

type Parsed = { ok: true; value: number } | { ok: false; error: string };

/** Empty is 0 (no limit). Commas and spaces are ignored. */
function parseAmount(text: string, options: { integer: boolean; max: number; label: string }): Parsed {
  const clean = text.replace(/[,\s]/gu, "");
  if (clean === "") return { ok: true, value: 0 };
  if (!/^\d+(\.\d+)?$/u.test(clean))
    return { ok: false, error: `${options.label}은(는) 0 이상의 숫자여야 합니다.` };
  const value = Number(clean);
  if (options.integer && !Number.isInteger(value))
    return { ok: false, error: `${options.label}은(는) 정수여야 합니다.` };
  if (!options.integer && !/^\d+(\.\d{1,2})?$/u.test(clean))
    return { ok: false, error: `${options.label}은(는) 소수점 둘째 자리까지 입력할 수 있습니다.` };
  if (!Number.isFinite(value) || value > options.max)
    return { ok: false, error: `${options.label}은(는) ${formatNumber(options.max)} 이하여야 합니다.` };
  return { ok: true, value };
}

const tokenField = { integer: true, max: limitBounds.tokens };
const krwField = { integer: false, max: limitBounds.krw };

function parseRate(draft: RateDraft, label: string, max: number): Parsed {
  if (draft.mode !== "value") return { ok: true, value: draft.mode === "unlimited" ? 0 : -1 };
  const parsed = parseAmount(draft.value, { integer: true, max, label });
  if (!parsed.ok) return parsed;
  if (parsed.value < 1) return { ok: false, error: `${label} 값을 1 이상으로 입력하세요.` };
  return parsed;
}

/** Field errors of a draft; only the given sections are checked (all when omitted). */
export function validateDraft(
  draft: LimitDraft,
  scope: LimitScope,
  sections: ReadonlySet<LimitSection> = allSections(scope),
): LimitErrors {
  const errors: LimitErrors = {};
  const check = (field: LimitField, parsed: Parsed): void => {
    if (!parsed.ok) errors[field] = parsed.error;
  };
  if (sections.has("daily")) {
    check("dailyTokens", parseAmount(draft.dailyTokens, { ...tokenField, label: "일간 토큰" }));
    check("dailyKrw", parseAmount(draft.dailyKrw, { ...krwField, label: "일간 금액" }));
  }
  if (sections.has("monthly")) {
    check("monthlyTokens", parseAmount(draft.monthlyTokens, { ...tokenField, label: "월간 토큰" }));
    check("monthlyKrw", parseAmount(draft.monthlyKrw, { ...krwField, label: "월간 금액" }));
  }
  if (sections.has("rpm")) check("rpm", parseRate(draft.rpm, "RPM", limitBounds.rpm));
  if (sections.has("tpm")) check("tpm", parseRate(draft.tpm, "TPM", limitBounds.tpm));
  if (scope === "api_key" && sections.has("budget"))
    check("budget", parseAmount(draft.budget, { ...krwField, label: "요청당 상한" }));
  if (sections.has("rpm") || sections.has("tpm")) {
    if (draft.note.length > limitBounds.note) errors.note = `메모는 ${String(limitBounds.note)}자까지입니다.`;
  }
  return errors;
}

/** The parts of a change, as the bulk dialog lets them be picked. */
export type LimitSection = "daily" | "monthly" | "rpm" | "tpm" | "budget";

export function allSections(scope: LimitScope): Set<LimitSection> {
  const sections = new Set<LimitSection>(["daily", "monthly", "rpm", "tpm"]);
  if (scope === "api_key") sections.add("budget");
  return sections;
}

const num = (text: string): number => Number(text.replace(/[,\s]/gu, "")) || 0;

type Body = Omit<LimitTargetWrite, "revision">;

function quotaBody(tokens: string, krw: string): Body["daily"] {
  const t = num(tokens);
  const k = num(krw);
  return t > 0 || k > 0 ? { limit_tokens: t, limit_krw: k } : null;
}

function rateBody(draft: RateDraft): NonNullable<Body["rpm"]> {
  if (draft.mode === "value") return { mode: "value", value: num(draft.value) };
  return { mode: draft.mode };
}

/** The request body of the given sections, all of them as the draft has them. */
export function bodyForSections(
  draft: LimitDraft,
  scope: LimitScope,
  sections: ReadonlySet<LimitSection>,
): Body {
  const body: Body = {};
  if (sections.has("daily")) body.daily = quotaBody(draft.dailyTokens, draft.dailyKrw);
  if (sections.has("monthly")) body.monthly = quotaBody(draft.monthlyTokens, draft.monthlyKrw);
  if (sections.has("rpm")) body.rpm = rateBody(draft.rpm);
  if (sections.has("tpm")) body.tpm = rateBody(draft.tpm);
  if (sections.has("rpm") || sections.has("tpm")) body.note = draft.note.trim();
  if (scope === "api_key" && sections.has("budget")) body.budget_limit_krw = num(draft.budget);
  return body;
}

function sameRate(a: RateDraft, b: RateDraft): boolean {
  return a.mode === b.mode && (a.mode !== "value" || num(a.value) === num(b.value));
}

/** The sections a draft changes compared with its baseline. */
export function changedSections(draft: LimitDraft, base: LimitDraft, scope: LimitScope): Set<LimitSection> {
  const changed = new Set<LimitSection>();
  if (num(draft.dailyTokens) !== num(base.dailyTokens) || num(draft.dailyKrw) !== num(base.dailyKrw))
    changed.add("daily");
  if (num(draft.monthlyTokens) !== num(base.monthlyTokens) || num(draft.monthlyKrw) !== num(base.monthlyKrw))
    changed.add("monthly");
  const noteChanged = draft.note.trim() !== base.note.trim();
  if (!sameRate(draft.rpm, base.rpm) || noteChanged) changed.add("rpm");
  if (!sameRate(draft.tpm, base.tpm) || noteChanged) changed.add("tpm");
  if (scope === "api_key" && num(draft.budget) !== num(base.budget)) changed.add("budget");
  return changed;
}

/** Whether the draft differs from its baseline in anything the server stores. */
export function draftDirty(draft: LimitDraft, base: LimitDraft, scope: LimitScope): boolean {
  return changedSections(draft, base, scope).size > 0;
}

// ── Display ─────────────────────────────────────────────────────────────────

/** "₩50,000 · 1,000,000 토큰", or "없음". */
export function describeQuota(value: { limit_tokens: number; limit_krw: number } | null): string {
  if (!value || (value.limit_tokens <= 0 && value.limit_krw <= 0)) return "없음";
  const parts: string[] = [];
  if (value.limit_krw > 0) parts.push(formatKRW(value.limit_krw));
  if (value.limit_tokens > 0) parts.push(`${formatNumber(value.limit_tokens)} 토큰`);
  return parts.join(" · ");
}

/** "60", "제한 없음" or "기본값 따름" for one dimension of an override. */
export function describeOverride(value: number | null | undefined): string {
  if (value === null || value === undefined) return rateModeLabels.inherit;
  if (value === 0) return rateModeLabels.unlimited;
  return formatNumber(value);
}

/** An effective per-minute limit: 0 is unlimited. */
export function describeRate(value: number): string {
  return value > 0 ? formatNumber(value) : "제한 없음";
}

/** One line per setting of a target's own state, for the bulk preview. */
export function describeOwn(own: LimitOwn, scope: LimitScope): Record<LimitSection, string> {
  return {
    daily: describeQuota(own.daily),
    monthly: describeQuota(own.monthly),
    rpm: describeOverride(own.rate_override?.rpm),
    tpm: describeOverride(own.rate_override?.tpm),
    budget:
      scope === "api_key" ? describeQuota({ limit_tokens: 0, limit_krw: own.budget_limit_krw ?? 0 }) : "",
  };
}

export const sectionLabels: Record<LimitSection, string> = {
  daily: "일간 한도",
  monthly: "월간 한도",
  rpm: "RPM",
  tpm: "TPM",
  budget: "요청당 상한",
};

/** The quota a row's meter shows: the one closest to its limit. */
export function primaryQuota(quotas: readonly LimitQuota[]): LimitQuota | undefined {
  let best: LimitQuota | undefined;
  for (const quota of quotas) {
    if (!best || quota.ratio > best.ratio || (quota.ratio === best.ratio && quota.own && !best.own))
      best = quota;
  }
  return best;
}

/** "warning" from 80%, "danger" from 100%. */
export function meterTone(ratio: number): "default" | "warning" | "danger" {
  if (ratio >= 1) return "danger";
  if (ratio >= 0.8) return "warning";
  return "default";
}

/** Used/limit of a quota in the unit that binds: KRW when it has a KRW limit. */
export function quotaUsageText(quota: LimitQuota): string {
  if (quota.limit_krw > 0) return `${formatKRW(quota.used_krw)} / ${formatKRW(quota.limit_krw)}`;
  return `${formatNumber(quota.used_tokens)} / ${formatNumber(quota.limit_tokens)} 토큰`;
}
