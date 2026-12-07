import { useQuery } from "@tanstack/react-query";

import { useAuth } from "@/app/auth/AuthProvider";
import { srErrorMessage } from "@/features/access/sr/sr-errors";
import { apiClient } from "@/shared/api/client";
import type { ItsmSrConfigSaveBody, ItsmSrTestBody } from "@/shared/api/domains/itsm-sr.schemas";
import { endpoints } from "@/shared/api/endpoints";
import { isAppError } from "@/shared/api/error";
import { safeAppErrorMessage } from "@/shared/errors/operational-messages";
import { useFeatureMutationAccess } from "@/shared/feature-access/use-feature-mutation-access";
import {
  assertFeatureRead,
  featureOwnedKey,
  type FeatureReadOwner,
} from "@/shared/hooks/use-feature-read-owner";
import { useMutationFeedback } from "@/shared/hooks/use-mutation-feedback";
import { containsPotentialSecret } from "@/shared/security/secrets";

const api = endpoints.domains.itsmSr;
export const itsmSrFeatureId = "access.itsm_sr";
export const itsmSrMarker = "itsm-sr-read";
export const itsmSrKeys = {
  all: ["access", "itsm-sr"] as const,
  config: ["access", "itsm-sr", "config"] as const,
};
const requestOptions = { routeId: itsmSrFeatureId } as const;

export function useItsmSrConfig(owner: FeatureReadOwner) {
  return useQuery({
    queryKey: featureOwnedKey(itsmSrKeys.config, owner),
    enabled: owner.readable,
    retry: false,
    queryFn: async ({ signal }) => {
      assertFeatureRead(owner, signal);
      const result = await apiClient.request(api.config, { ...requestOptions, signal });
      assertFeatureRead(owner, signal);
      return result;
    },
  });
}

export const writeScopeReason =
  "ITSM SR 설정을 바꾸거나 시험하려면 admin:write 권한이 필요합니다. 팀 관리자와 읽기 전용 관리자는 설정을 볼 수만 있습니다.";
export const conflictMessage =
  "다른 관리자가 먼저 ITSM SR 설정을 저장했습니다. 지금 편집한 내용은 저장되지 않았습니다.";

const messages: Readonly<Record<string, string>> = {
  itsm_sr_config_conflict: conflictMessage,
  itsm_sr_config_unavailable: "ITSM SR 설정을 읽지 못했습니다. 잠시 후 다시 시도하세요.",
  itsm_sr_config_save_failed: "ITSM SR 설정을 저장하지 못했습니다. 잠시 후 다시 시도하세요.",
  encrypt_failed: "인증 키를 암호화하지 못해 저장하지 않았습니다. 게이트웨이 비밀키 설정을 확인하세요.",
  scope_denied: writeScopeReason,
  invalid_body: "요청 형식을 확인하지 못했습니다. 화면을 새로 고친 뒤 다시 시도하세요.",
};

/**
 * Messages of the settings screen. A configuration the server refuses names the item in its
 * message (written for administrators, in Korean), so that one is shown as it is.
 */
export function itsmSrErrorMessage(error: unknown, fallback: string): string {
  if (!isAppError(error)) return fallback;
  const code = error.code?.trim() ?? "";
  if (code === "invalid_itsm_sr_config") {
    const detail = error.message.trim();
    const safe =
      detail && detail.length <= 300 && !containsPotentialSecret(detail) && !/^HTTP \d+$/u.test(detail);
    return safe ? `저장하지 않았습니다: ${detail}` : "설정에 고칠 항목이 있어 저장하지 않았습니다.";
  }
  if (Object.hasOwn(messages, code)) return messages[code] as string;
  if (error.status === 401 || error.status === 403) return writeScopeReason;
  return srErrorMessage(error, fallback, safeAppErrorMessage);
}

export const isConfigConflict = (error: unknown): boolean =>
  isAppError(error) && error.code === "itsm_sr_config_conflict";

/**
 * Saving and testing need admin:write; the server refuses a team admin and a read-only
 * administrator (who still read the settings). The server decides; this explains.
 */
export function useItsmSrWrites() {
  const auth = useAuth();
  const signedOut = auth.mode !== "authenticated";
  const hasWrite = auth.user
    ? auth.user.scopes.includes("admin:write") && auth.user.role !== "team_admin"
    : signedOut;
  const access = useFeatureMutationAccess([itsmSrFeatureId], hasWrite, writeScopeReason);
  const options = { ...requestOptions, retryUnauthorized: false } as const;
  const save = useMutationFeedback({
    observation: "save",
    mutate: (body: ItsmSrConfigSaveBody) => {
      access.assertCurrent();
      return apiClient.request(api.save, { ...options, body });
    },
    // The issue forms read the policy from the key lists.
    invalidates: [itsmSrKeys.all, ["access", "api-keys"], ["me", "keys"]],
    successMessage: (result) => `ITSM SR 설정을 저장했습니다(버전 ${String(result.version)}).`,
    errorMessage: "ITSM SR 설정을 저장하지 못했습니다.",
    errorFormatter: itsmSrErrorMessage,
  });
  const test = useMutationFeedback({
    observation: "test",
    mutate: (body: ItsmSrTestBody) => {
      access.assertCurrent();
      return apiClient.request(api.test, { ...options, body });
    },
    errorMessage: "연결 테스트를 하지 못했습니다.",
    errorFormatter: itsmSrErrorMessage,
  });
  return { access, save, test };
}
export type ItsmSrWrites = ReturnType<typeof useItsmSrWrites>;
