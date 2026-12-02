import { isAppError } from "@/shared/api/error";
import type { Translate } from "@/shared/i18n";

/** A message that never repeats server text: the status decides what the user is told. */
export function consoleErrorMessage(error: unknown, t: Translate): string {
  if (isAppError(error)) {
    if (error.status === 404 && error.code === "key_not_found")
      return t(
        "선택한 API 키를 찾을 수 없습니다. 키 필터를 지우고 다시 시도하세요.",
        "The selected API key was not found. Clear the key filter and try again.",
      );
    if (error.status === 401 || error.kind === "auth")
      return t("로그인이 만료되었습니다. 다시 로그인하세요.", "Your session expired. Sign in again.");
    if (error.status === 403 || error.kind === "permission")
      return t("이 정보를 볼 권한이 없습니다.", "You are not allowed to view this information.");
    if (error.status === 404)
      return t(
        "이 서버에서 아직 제공하지 않는 정보입니다. 서버 버전을 확인하세요.",
        "This server does not provide this information yet. Check the server version.",
      );
    if (error.status === 429)
      return t("요청이 많습니다. 잠시 후 다시 시도하세요.", "Too many requests. Try again in a moment.");
    if (error.kind === "network" || error.kind === "timeout")
      return t(
        "서버에 연결하지 못했습니다. 네트워크를 확인하고 다시 시도하세요.",
        "Could not reach the server. Check your network and try again.",
      );
  }
  return t("일시적인 문제로 불러오지 못했습니다. 다시 시도하세요.", "Something went wrong. Try again.");
}
