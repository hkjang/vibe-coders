import { isAppError } from "@/shared/api/error";
import { safeAppErrorMessage } from "@/shared/errors/operational-messages";

import { srServerReason, srShownReasons } from "./sr-model";

// Messages of the SR error codes (docs/ADMIN_GUIDE.md "ITSM SR 연동"), for the issue forms.

const srErrorMessages: Readonly<Record<string, string>> = {
  sr_required: "ITSM SR 번호를 입력해야 키를 발급할 수 있습니다.",
  sr_invalid_format:
    "SR 번호 형식이 맞지 않습니다. 64자 이하의 영문·한글·숫자와 - _ . / # : 로, 안내된 형식에 맞춰 입력하세요.",
  sr_in_use:
    "이 SR 번호를 쓰는 사용 중인 키가 이미 있습니다. 같은 SR로는 활성 키를 하나만 둘 수 있으니 기존 키를 교체하거나 다른 SR을 쓰세요.",
  sr_rejected: "ITSM이 이 SR을 승인하지 않아 키를 발급하지 않았습니다.",
  sr_field_missing:
    "ITSM 응답에 꼭 있어야 하는 값이 없어 키를 발급하지 않았습니다. ITSM에서 SR 내용을 확인하세요.",
  sr_field_invalid:
    "ITSM 응답의 값을 키에 적용할 수 없어 발급하지 않았습니다(숫자가 아닌 값, 모르는 권한 이름, 지난 날짜, 겹치는 권한·모델이 없는 경우 등).",
  sr_check_invalid_response:
    "ITSM 응답을 읽을 수 없어 SR을 확인하지 못했습니다. 관리자에게 ITSM SR 연동의 확인 URL 설정을 문의하세요.",
  sr_check_unavailable: "ITSM에 연결하지 못해 SR을 확인할 수 없습니다. 잠시 후 다시 시도하세요.",
  sr_config_incomplete:
    "SR 확인 설정이 끝나지 않아 지금은 키를 발급할 수 없습니다. 관리자에게 ITSM SR 연동 설정(확인 URL·인증 키)을 요청하세요.",
  sr_check_rate_limited: "SR 확인을 너무 자주 요청했습니다. 1분쯤 뒤에 다시 시도하세요.",
  sr_config_unavailable:
    "SR 설정이나 SR 사용 여부를 확인하지 못해 키를 발급하지 않았습니다. 잠시 후 다시 시도하세요.",
  sr_scope_exceeded: "ITSM SR이 허용한 API 범위를 넘을 수 없습니다.",
};

/** Messages for the SR error codes; anything else falls through to `fallbackFormatter`. */
export function srErrorMessage(
  error: unknown,
  fallback: string,
  fallbackFormatter: (error: unknown, fallback: string) => string = safeAppErrorMessage,
): string {
  const code = isAppError(error) ? error.code?.trim() : undefined;
  if (!code || !Object.hasOwn(srErrorMessages, code)) return fallbackFormatter(error, fallback);
  const reason = srServerReason(error);
  return reason
    ? `${srErrorMessages[code]} ${srShownReasons[code]}: ${reason}`
    : (srErrorMessages[code] as string);
}

/** True for the codes that concern the SR the person entered (shown at the SR input). */
export function isSrError(error: unknown): boolean {
  const code = isAppError(error) ? error.code?.trim() : undefined;
  return Boolean(code && Object.hasOwn(srErrorMessages, code));
}
