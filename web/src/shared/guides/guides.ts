/**
 * The console's PDF guides, static files of this build (web/public/guides → dist/guides).
 * The Go server serves every /app/* file without authentication, so the login screen can
 * link them. `/app/` is Vite's `base` and the router's basename.
 */
export interface ConsoleGuide {
  id: "user" | "admin" | "api-key" | "limits";
  title: { ko: string; en: string };
  url: string;
  /** The name a download is saved under. */
  fileName: string;
}

export const userGuide: ConsoleGuide = {
  id: "user",
  title: { ko: "사용자 가이드", en: "User guide" },
  url: "/app/guides/console-user-guide.pdf",
  fileName: "콘솔-사용자-가이드.pdf",
};

export const adminGuide: ConsoleGuide = {
  id: "admin",
  title: { ko: "관리자 가이드", en: "Administrator guide" },
  url: "/app/guides/console-admin-guide.pdf",
  fileName: "콘솔-관리자-가이드.pdf",
};

/** The beginner's guide to issuing an API key. */
export const apiKeyGuide: ConsoleGuide = {
  id: "api-key",
  title: { ko: "API 키 발급 가이드", en: "API key issuance guide" },
  url: "/app/guides/api-key-issuance-guide.pdf",
  fileName: "API-키-발급-가이드.pdf",
};

/** RPM·TPM, daily and monthly spend limits, per-request caps and retrying after 429/503. */
export const limitsGuide: ConsoleGuide = {
  id: "limits",
  title: { ko: "사용 한도 가이드", en: "Usage limits guide" },
  url: "/app/guides/usage-limits-guide.pdf",
  fileName: "사용-한도-가이드.pdf",
};

export const apiKeyGuideUrl = apiKeyGuide.url;
export const apiKeyGuideFileName = apiKeyGuide.fileName;

/** The guides a reader is offered: the administrator guide only to those who can open the admin screens. */
export function consoleGuides(includeAdmin: boolean): ConsoleGuide[] {
  return includeAdmin
    ? [userGuide, adminGuide, apiKeyGuide, limitsGuide]
    : [userGuide, apiKeyGuide, limitsGuide];
}
