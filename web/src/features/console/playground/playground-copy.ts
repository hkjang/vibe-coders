import type { LocaleFormat, Translate } from "@/shared/i18n";

import type { PlaygroundFailure } from "./playground-stream";

export interface FailureCopy {
  title: string;
  /** Plain text. For a policy block this is the server's own explanation. */
  detail?: string;
  tone: "danger" | "warning";
  /** Offer "ask again"; false when asking again cannot help. */
  retry: boolean;
  /** Offer a way to the API keys page. */
  keys: boolean;
}

/** How a failed answer is explained. Only `scope`, `blocked` and `invalid` quote the server. */
export function failureCopy(failure: PlaygroundFailure, t: Translate, hasPartial: boolean): FailureCopy {
  const kept = hasPartial
    ? t(" 받은 부분까지는 위에 그대로 있습니다.", " What had arrived is kept above.")
    : "";
  switch (failure.kind) {
    case "no_key":
      return {
        title: t("사용할 수 있는 API 키가 없습니다.", "You have no usable API key."),
        detail: t(
          "플레이그라운드는 내 키로 요청을 보냅니다. 키를 발급한 뒤 다시 시도하세요.",
          "The playground sends requests with one of your keys. Issue a key, then try again.",
        ),
        tone: "warning",
        retry: false,
        keys: true,
      };
    case "scope":
      return {
        title: t("이 키로는 대화할 수 없습니다.", "This key may not chat."),
        detail:
          failure.serverMessage ??
          t(
            "채팅 권한(chat:completion)이 있는 키가 필요합니다. 키 권한을 확인하세요.",
            "A key with the chat scope (chat:completion) is needed. Check the key's scopes.",
          ),
        tone: "warning",
        retry: false,
        keys: true,
      };
    case "session_required":
      return {
        title: t("로그인한 계정으로만 쓸 수 있습니다.", "Sign in with your account to use this."),
        detail: t(
          "플레이그라운드는 API 키로 연 세션에서는 쓸 수 없습니다. 계정으로 로그인한 뒤 다시 시도하세요.",
          "The playground is not available to a session opened with an API key. Sign in with your account, then try again.",
        ),
        tone: "warning",
        retry: false,
        keys: false,
      };
    case "key_not_found":
      return {
        title: t("선택한 키를 찾을 수 없습니다.", "The selected key was not found."),
        detail: t(
          "폐기되었거나 내 키가 아닙니다. 설정에서 다른 키를 고르세요.",
          "It was revoked or is not yours. Pick another key in the settings.",
        ),
        tone: "warning",
        retry: false,
        keys: true,
      };
    case "rate_limited":
      return {
        title: t("요청이 너무 많습니다.", "Too many requests."),
        detail:
          failure.retryAfterSeconds !== undefined && failure.retryAfterSeconds > 0
            ? t(
                `${String(failure.retryAfterSeconds)}초 뒤에 다시 시도하세요. 대화는 그대로 있습니다.`,
                `Try again in ${String(failure.retryAfterSeconds)} seconds. Your conversation is kept.`,
              )
            : t(
                "잠시 후 다시 시도하세요. 대화는 그대로 있습니다.",
                "Try again in a moment. Your conversation is kept.",
              ),
        tone: "warning",
        retry: true,
        keys: false,
      };
    case "blocked":
      return {
        title: t("정책에 따라 요청이 차단되었습니다.", "The request was blocked by policy."),
        detail:
          failure.serverMessage ??
          t("자세한 이유는 관리자에게 문의하세요.", "Ask an administrator for the reason."),
        tone: "warning",
        retry: false,
        keys: false,
      };
    case "invalid":
      return {
        title: t("요청을 처리할 수 없습니다.", "The request could not be handled."),
        detail:
          failure.serverMessage ??
          t("설정값을 확인한 뒤 다시 시도하세요.", "Check the settings, then try again."),
        tone: "warning",
        retry: true,
        keys: false,
      };
    case "auth":
      return {
        title: t("로그인이 만료되었습니다.", "Your session has expired."),
        detail: t(
          "다시 로그인하면 계속할 수 있습니다. 대화는 이 화면을 떠나면 사라집니다.",
          "Sign in again to continue. The conversation is lost once you leave this screen.",
        ),
        tone: "danger",
        retry: true,
        keys: false,
      };
    case "network":
      return {
        title: t("게이트웨이에 연결할 수 없습니다.", "The gateway cannot be reached."),
        detail: t(
          "네트워크를 확인한 뒤 다시 시도하세요. 대화는 그대로 있습니다.",
          "Check your network, then try again. Your conversation is kept.",
        ),
        tone: "danger",
        retry: true,
        keys: false,
      };
    case "interrupted":
      return {
        title: t("답변 도중 연결이 끊겼습니다.", "The answer was cut off."),
        detail: `${t("다시 요청할 수 있습니다.", "You can ask again.")}${kept}`,
        tone: "danger",
        retry: true,
        keys: false,
      };
    default:
      return {
        title: t("서버가 요청을 처리하지 못했습니다.", "The server could not handle the request."),
        detail: `${t("잠시 후 다시 시도하세요.", "Please try again in a moment.")}${kept}`,
        tone: "danger",
        retry: true,
        keys: false,
      };
  }
}

/** 850 → "850ms", 1234 → "1.23s" (ko: "1.23초"). */
export function durationText(milliseconds: number, t: Translate, format: LocaleFormat): string {
  if (milliseconds < 1000) return `${format.number(milliseconds)}ms`;
  return t(`${format.number(milliseconds / 1000, 2)}초`, `${format.number(milliseconds / 1000, 2)}s`);
}
