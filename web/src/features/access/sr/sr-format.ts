import { apiKeyScopeOptions } from "@/features/access/users/api-key-scopes";
import type { SrApplied, SrPolicy } from "@/shared/api/domains/itsm-sr.schemas";
import { formatDateTime, formatKRW, formatNumber } from "@/shared/utils/format";

import type { SrTone } from "./sr-model";

// How a check and an SR's values read on screen. Loaded with the SR tools, not the key lists.

const srOutcomes: Readonly<Record<string, { label: string; tone: SrTone; description: string }>> = {
  verified: { label: "확인됨", tone: "success", description: "ITSM이 이 SR을 승인했습니다." },
  not_checked: {
    label: "형식만 확인",
    tone: "info",
    description: "확인 URL을 쓰지 않는 설정이라 ITSM에 묻지 않고 형식만 확인했습니다.",
  },
  rejected: { label: "거절", tone: "danger", description: "ITSM이 이 SR을 승인하지 않았습니다." },
  unavailable: {
    label: "확인 불가",
    tone: "warning",
    description: "ITSM에 연결하지 못했습니다(시간 초과, 연결 실패 또는 ITSM 서버 오류).",
  },
  invalid_response: {
    label: "확인 불가",
    tone: "danger",
    description:
      "ITSM 응답을 읽을 수 없습니다(JSON이 아니거나 승인 값이 true·false가 아니거나 다른 주소로 보냄).",
  },
  field_error: {
    label: "반환 값 오류",
    tone: "danger",
    description: "ITSM 응답의 값을 키에 쓸 수 없습니다. 아래 항목별 오류를 확인하세요.",
  },
};

/** How a check (`outcome`) reads to the person issuing the key. */
export function srOutcomeInfo(outcome: string): { label: string; tone: SrTone; description: string } {
  return (
    srOutcomes[outcome] ?? {
      label: "결과 확인 필요",
      tone: "warning",
      description: "이 화면이 모르는 확인 결과입니다. 발급 여부는 서버가 다시 판단합니다.",
    }
  );
}

/** The input's help line: the administrator's text, then whether it may stay empty. */
export function srFieldDescription(policy: SrPolicy, required: boolean): string {
  const help = policy.help_text.trim() || "ITSM에서 승인받은 서비스 요청(SR) 번호를 입력하세요.";
  const optional = required ? "" : " 비워 두면 SR 없이 발급합니다.";
  const verify = policy.verify_enabled
    ? " 발급할 때 ITSM에서 이 SR을 확인하며, 'SR 확인'으로 결과를 미리 볼 수 있습니다."
    : "";
  return `${help}${optional}${verify}`;
}

/** A return field value as text. */
export function srValueText(value: unknown): string {
  if (value === null || value === undefined || value === "") return "값 없음";
  if (typeof value === "string") return value;
  if (typeof value === "number")
    return Number.isFinite(value) ? value.toLocaleString("ko-KR") : String(value);
  if (typeof value === "boolean") return value ? "예" : "아니오";
  if (Array.isArray(value)) return value.length ? value.map(srValueText).join(", ") : "값 없음";
  try {
    return JSON.stringify(value);
  } catch {
    return "표시할 수 없는 값";
  }
}

function scopeText(scope: string): string {
  const known = apiKeyScopeOptions.find((option) => option.value === scope);
  return known ? `${known.label} (${scope})` : scope;
}

/** What an SR applies to a key, as label/value lines, in a fixed order. */
export function srAppliedItems(
  applied: SrApplied | null | undefined,
): Array<{ key: string; label: string; value: string }> {
  if (!applied) return [];
  const items: Array<{ key: string; label: string; value: string }> = [];
  const positive = (value: number | null | undefined): value is number =>
    typeof value === "number" && Number.isFinite(value) && value > 0;
  const add = (key: string, label: string, value: string): void => {
    items.push({ key, label, value });
  };
  if (positive(applied.rpm)) add("rpm", "분당 요청 수(RPM)", `${formatNumber(applied.rpm)}회`);
  if (positive(applied.tpm)) add("tpm", "분당 토큰 수(TPM)", `${formatNumber(applied.tpm)}토큰`);
  if (positive(applied.daily_tokens))
    add("daily_tokens", "일 토큰 한도", `${formatNumber(applied.daily_tokens)}토큰`);
  if (positive(applied.monthly_tokens))
    add("monthly_tokens", "월 토큰 한도", `${formatNumber(applied.monthly_tokens)}토큰`);
  if (positive(applied.daily_krw)) add("daily_krw", "일 금액 한도", formatKRW(applied.daily_krw));
  if (positive(applied.monthly_krw)) add("monthly_krw", "월 금액 한도", formatKRW(applied.monthly_krw));
  if (positive(applied.budget_krw)) add("budget_krw", "요청 1건 비용 상한", formatKRW(applied.budget_krw));
  if (applied.scopes?.length) add("scopes", "권한 범위", applied.scopes.map(scopeText).join(", "));
  if (applied.allowed_models?.length) add("allowed_models", "허용 모델", applied.allowed_models.join(", "));
  if (applied.expires_at) add("expires_at", "만료 시각", formatDateTime(applied.expires_at));
  return items;
}
