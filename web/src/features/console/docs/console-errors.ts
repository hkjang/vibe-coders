import { isAppError } from "@/shared/api/error";
import type { Translate } from "@/shared/i18n";

/**
 * A failure in the user's language. Like the console's shared error text it never
 * echoes a raw server message; it only adds English.
 */
export function consoleErrorMessage(error: unknown, t: Translate, fallback?: string): string {
  const generic = fallback ?? t("잠시 후 다시 시도하세요.", "Please try again in a moment.");
  if (!isAppError(error)) return generic;
  if (error.code === "playground_session_required")
    return t(
      "플레이그라운드는 계정으로 로그인한 세션에서만 쓸 수 있습니다. API 키가 아닌 계정으로 로그인하세요.",
      "The playground is only available when signed in with your account, not with an API key.",
    );
  if (error.code === "ip_denied")
    return t(
      "허용되지 않은 위치(IP)에서 보낸 요청이라 거절되었습니다. 관리자에게 문의하세요.",
      "The request came from a network address (IP) that is not allowed. Ask an administrator.",
    );
  switch (error.kind) {
    case "aborted":
      return t("요청이 취소되었습니다.", "The request was cancelled.");
    case "auth":
      return t(
        "로그인이 만료되었습니다. 다시 로그인해 주세요.",
        "Your session has expired. Please sign in again.",
      );
    case "permission":
      return t("이 작업을 수행할 권한이 없습니다.", "You do not have permission to do this.");
    case "contract":
      return t("서버 응답 형식을 확인할 수 없습니다.", "The server answered in an unexpected format.");
    case "network":
      return t(
        "게이트웨이에 연결할 수 없습니다. 네트워크를 확인하세요.",
        "The gateway cannot be reached. Check your network.",
      );
    case "timeout":
      return t("요청 시간이 초과되었습니다.", "The request timed out.");
    case "http":
      if (error.status === 429)
        return t(
          "요청이 너무 많습니다. 잠시 후 다시 시도하세요.",
          "Too many requests. Please try again in a little while.",
        );
      if (error.status !== undefined && error.status >= 500)
        return t(
          "서버가 요청을 처리하지 못했습니다. 잠시 후 다시 시도하세요.",
          "The server could not handle the request. Please try again in a moment.",
        );
      return generic;
  }
  return generic;
}

export function requestIdOf(error: unknown): string | undefined {
  return isAppError(error) ? error.requestId : undefined;
}
