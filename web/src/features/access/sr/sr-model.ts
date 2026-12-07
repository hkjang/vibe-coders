import type { ApiKeyPublic } from "@/shared/api/domains/access.schemas";
import type { SrApplied, SrCapturedField } from "@/shared/api/domains/itsm-sr.schemas";
import { isAppError } from "@/shared/api/error";
import { containsPotentialSecret } from "@/shared/security/secrets";

// The SR a key records, as the key lists show it (docs/ADMIN_GUIDE.md "ITSM SR 연동").
// The issue forms' rules live in sr-rules.ts, loaded with the forms.

export type SrTone = "danger" | "info" | "muted" | "success" | "warning";

const srStatuses: Readonly<Record<string, { label: string; tone: SrTone }>> = {
  verified: { label: "ITSM 확인됨", tone: "success" },
  not_verified: { label: "확인 없이 입력", tone: "info" },
  check_unavailable: { label: "ITSM 연결 불가로 확인 없이 발급", tone: "warning" },
  "": { label: "SR 없음", tone: "muted" },
};

/** The badge of the SR status a key records. */
export function srStatusInfo(status: string | null | undefined): { label: string; tone: SrTone } {
  return srStatuses[status ?? ""] ?? { label: "확인 상태 알 수 없음", tone: "muted" };
}

/** The SR a key records, from a key row or from an issue response. */
export interface SrRecord {
  number: string;
  status: string;
  checkedAt: string;
  fields: readonly SrCapturedField[];
  applied: SrApplied;
  message?: string;
}

/** The key's SR, or undefined when the server does not record SRs (before v0.86.189). */
export function keySrRecord(
  row: Partial<Pick<ApiKeyPublic, "sr_number" | "sr_status" | "sr_checked_at" | "sr_fields" | "sr_applied">>,
): SrRecord | undefined {
  if (typeof row.sr_status !== "string") return undefined;
  return {
    number: row.sr_number ?? "",
    status: row.sr_status,
    checkedAt: row.sr_checked_at ?? "",
    fields: row.sr_fields ?? [],
    applied: row.sr_applied ?? {},
  };
}

/** Text the admin key list searches: the SR number. */
export function keySrSearchText(row: Partial<Pick<ApiKeyPublic, "sr_number">>): string {
  return row.sr_number ?? "";
}

/** Codes whose server message is written to be shown: the ITSM's reason, the SR's scopes. */
export const srShownReasons: Readonly<Record<string, string>> = {
  sr_rejected: "ITSM 사유",
  sr_scope_exceeded: "서버 안내",
};

/** The reason the server passes on to be shown (at most 300 characters), or "". */
export function srServerReason(error: unknown): string {
  if (!isAppError(error) || !error.code || !Object.hasOwn(srShownReasons, error.code)) return "";
  const reason = error.message.trim();
  if (!reason || reason === error.code || /^HTTP \d+$/u.test(reason) || containsPotentialSecret(reason))
    return "";
  return [...reason].slice(0, 300).join("");
}
