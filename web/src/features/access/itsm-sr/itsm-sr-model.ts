import {
  srApplyTargets,
  srFieldTypes,
  srRoutes,
  type ItsmSrConfig,
  type ItsmSrConfigWrite,
  type SrApplyTarget,
  type SrFieldType,
  type SrRoute,
} from "@/shared/api/domains/itsm-sr.schemas";

// The editor of the ITSM SR settings (docs/ADMIN_GUIDE.md "ITSM SR 연동"). The draft keeps
// every input as typed; `toConfig` turns it into the body the server validates again.

export const srRouteInfo: Readonly<Record<SrRoute, { label: string; description: string }>> = {
  admin_console: {
    label: "관리자 콘솔",
    description: "관리자·팀 관리자가 이 콘솔의 '사용자와 팀' 화면에서 사용자 키를 발급할 때",
  },
  self_service: {
    label: "직접 발급",
    description: "사용자가 내 홈이나 내 콘솔의 'API 키' 화면에서 자기 키를 발급할 때",
  },
  service_account: {
    label: "서비스 계정",
    description: "역할을 service_account 로 하거나 서비스 계정을 골라 키를 발급할 때",
  },
  api: {
    label: "관리 API",
    description: "관리자 토큰(ADMIN_TOKEN)이나 인증 없는 관리 API로 발급할 때(스크립트·자동화)",
  },
};

export const srFieldTypeLabels: Readonly<Record<SrFieldType, string>> = {
  string: "문자열",
  number: "숫자",
  boolean: "참·거짓",
  list: "목록",
};

export const srApplyLabels: Readonly<Record<SrApplyTarget, string>> = {
  none: "기록만 (적용 안 함)",
  rpm: "분당 요청 수(RPM)",
  tpm: "분당 토큰 수(TPM)",
  daily_tokens: "일 토큰 한도",
  monthly_tokens: "월 토큰 한도",
  daily_krw: "일 금액 한도(원)",
  monthly_krw: "월 금액 한도(원)",
  budget_krw: "요청 1건 비용 상한(원)",
  scopes: "권한 범위(활용 API 종류)",
  allowed_models: "허용 모델",
  expires_at: "만료일(날짜·시각)",
  expires_in_days: "만료(발급 후 일수)",
};

/** The field types each apply target reads. `none` only records the value. */
export const srApplyTypes: Readonly<Record<SrApplyTarget, readonly SrFieldType[]>> = {
  none: srFieldTypes,
  rpm: ["number"],
  tpm: ["number"],
  daily_tokens: ["number"],
  monthly_tokens: ["number"],
  daily_krw: ["number"],
  monthly_krw: ["number"],
  budget_krw: ["number"],
  expires_in_days: ["number"],
  scopes: ["list"],
  allowed_models: ["list"],
  expires_at: ["string"],
};

export const srApplyHelp: Partial<Readonly<Record<SrApplyTarget, string>>> = {
  scopes:
    "값은 chat:completion, embeddings:create, models:read, mcp:use 처럼 게이트웨이 권한 이름이어야 합니다. ITSM 값이 다르면 값 매핑으로 바꾸세요. 모르는 값이면 발급을 거부합니다. 문자열이면 쉼표로 나눕니다.",
  allowed_models: "문자열이면 쉼표로 나눕니다. 키에 이미 정한 모델과 겹치는 모델만 남습니다.",
  expires_at: "RFC3339 시각이나 YYYY-MM-DD(그날 23:59:59 KST)를 읽습니다. 지난 날짜면 발급을 거부합니다.",
  expires_in_days: "발급한 때부터 며칠 뒤에 만료할지입니다.",
};

export const valueMapTypes: readonly SrFieldType[] = ["string", "list"];
export const maxSrFields = 20;

const isRoute = (value: string): value is SrRoute => (srRoutes as readonly string[]).includes(value);
export const isApplyTarget = (value: string): value is SrApplyTarget =>
  (srApplyTargets as readonly string[]).includes(value);
export const isFieldType = (value: string): value is SrFieldType =>
  (srFieldTypes as readonly string[]).includes(value);

/** Whether a field of `type` may apply to `apply`. Unknown values are never compatible. */
export function applyAccepts(apply: string, type: string): boolean {
  return isApplyTarget(apply) && isFieldType(type) && srApplyTypes[apply].includes(type);
}

export interface ValueMapRow {
  from: string;
  to: string;
}

export interface FieldDraft {
  /** A local identity for React lists; never sent. */
  id: number;
  key: string;
  label: string;
  path: string;
  type: string;
  required: boolean;
  apply: string;
  valueMap: ValueMapRow[];
}

export type AuthKeyAction = "keep" | "replace" | "clear";

export interface ItsmSrDraft {
  required: boolean;
  routes: string[];
  label: string;
  placeholder: string;
  helpText: string;
  pattern: string;
  uniqueActive: boolean;
  verifyEnabled: boolean;
  url: string;
  method: string;
  srParam: string;
  sendRequester: boolean;
  timeoutMs: string;
  resultPath: string;
  messagePath: string;
  onError: string;
  authEnabled: boolean;
  authHeader: string;
  authScheme: string;
  /** Whether a key is stored on the server (from the last read). */
  authKeySet: boolean;
  /** The check URL the stored key was saved for; the key follows that host only. */
  savedUrl: string;
  authKeyAction: AuthKeyAction;
  /** A new key, write-only; held only in this draft and never displayed back. */
  authKey: string;
  fields: FieldDraft[];
}

let nextFieldId = 0;
export const newFieldId = (): number => ++nextFieldId;

export function emptyField(): FieldDraft {
  return {
    id: newFieldId(),
    key: "",
    label: "",
    path: "",
    type: "string",
    required: false,
    apply: "none",
    valueMap: [],
  };
}

export function draftFromConfig(config: ItsmSrConfig): ItsmSrDraft {
  const { verify } = config;
  return {
    required: config.required,
    routes: [...config.routes],
    label: config.label,
    placeholder: config.placeholder,
    helpText: config.help_text,
    pattern: config.pattern,
    uniqueActive: config.unique_active,
    verifyEnabled: verify.enabled,
    url: verify.url,
    method: verify.method,
    srParam: verify.sr_param,
    sendRequester: verify.send_requester,
    timeoutMs: String(verify.timeout_ms),
    resultPath: verify.result_path,
    messagePath: verify.message_path,
    onError: verify.on_error,
    authEnabled: verify.auth.enabled,
    authHeader: verify.auth.header,
    authScheme: verify.auth.scheme,
    authKeySet: verify.auth.key_set,
    savedUrl: verify.url,
    authKeyAction: "keep",
    authKey: "",
    fields: config.fields.map((field) => ({
      id: newFieldId(),
      key: field.key,
      label: field.label,
      path: field.path,
      type: field.type,
      required: field.required,
      apply: field.apply,
      valueMap: Object.entries(field.value_map).map(([from, to]) => ({ from, to })),
    })),
  };
}

const timeoutNumber = (text: string): number => Number(text.replace(/[,\s]/gu, ""));

/** The configuration the draft describes, as the server reads it. */
export function configFromDraft(draft: ItsmSrDraft): ItsmSrConfigWrite {
  return {
    required: draft.required,
    routes: srRoutes.filter((route) => draft.routes.includes(route)),
    label: draft.label.trim(),
    placeholder: draft.placeholder.trim(),
    help_text: draft.helpText.trim(),
    pattern: draft.pattern,
    unique_active: draft.uniqueActive,
    verify: {
      enabled: draft.verifyEnabled,
      url: draft.url.trim(),
      method: draft.method,
      sr_param: draft.srParam.trim(),
      send_requester: draft.sendRequester,
      timeout_ms: timeoutNumber(draft.timeoutMs),
      result_path: draft.resultPath.trim(),
      message_path: draft.messagePath.trim(),
      on_error: draft.onError,
      auth: {
        enabled: draft.authEnabled,
        header: draft.authHeader.trim(),
        scheme: draft.authScheme.trim(),
      },
    },
    fields: draft.fields.map((field) => {
      const valueMap = Object.fromEntries(
        field.valueMap.map((row) => [row.from.trim(), row.to.trim()] as const).filter(([from]) => from),
      );
      return {
        key: field.key.trim(),
        label: field.label.trim(),
        path: field.path.trim(),
        type: field.type,
        required: field.required,
        apply: field.apply,
        ...(valueMapTypes.includes(field.type as SrFieldType) && Object.keys(valueMap).length
          ? { value_map: valueMap }
          : {}),
      };
    }),
  };
}

/** The `auth_key` of a save: omitted keeps the stored key, "" clears it, a value replaces it. */
export function authKeyBody(draft: ItsmSrDraft): { auth_key?: string } {
  if (draft.authKeyAction === "clear") return { auth_key: "" };
  if (draft.authKeyAction === "replace" && draft.authKey.trim()) return { auth_key: draft.authKey.trim() };
  return {};
}

/** The scheme and host of a check URL (`{sr}` may stand anywhere), or "" when it has none. */
export function checkUrlOrigin(url: string): string {
  try {
    const parsed = new URL(url.trim().replaceAll("{sr}", "SR"));
    return parsed.host ? `${parsed.protocol}//${parsed.host}`.toLowerCase() : "";
  } catch {
    return "";
  }
}

/**
 * Whether the draft moves the check URL away from the host its stored key was saved for.
 * The server then neither saves nor tests with the stored key: it must be entered again.
 */
export function storedKeyHostChanged(draft: ItsmSrDraft): boolean {
  if (!draft.authKeySet || draft.authKeyAction !== "keep") return false;
  const saved = checkUrlOrigin(draft.savedUrl);
  return saved === "" || checkUrlOrigin(draft.url) !== saved;
}

/** Compares drafts by what a save would send (field order matters; local ids do not). */
export function draftFingerprint(draft: ItsmSrDraft): string {
  return JSON.stringify([
    configFromDraft(draft),
    draft.authKeyAction,
    draft.authKeyAction === "replace" ? draft.authKey : "",
    // Raw inputs whose normalised form could hide an edit (e.g. "5000" and "5,000").
    draft.timeoutMs,
    draft.fields.map((field) => field.valueMap),
  ]);
}

const characters = (text: string): number => [...text].length;
const fieldKeyPattern = /^[a-z][a-z0-9_]{0,39}$/u;
const srParamPattern = /^[A-Za-z0-9_.-]{1,64}$/u;
const headerNamePattern = /^[A-Za-z0-9-]{1,64}$/u;
const schemePattern = /^[A-Za-z0-9_.-]{0,32}$/u;
/** Headers the gateway sets itself; the server refuses them as the authentication header. */
const reservedHeaders = new Set([
  "host",
  "content-length",
  "content-type",
  "transfer-encoding",
  "connection",
  "upgrade",
  "te",
  "trailer",
  "keep-alive",
  "proxy-connection",
  "accept",
  "user-agent",
]);
// Control and format (invisible) characters, which the server refuses in every text.
const hiddenCharacter = /[\p{Cc}\p{Cf}]/u;

/** A dotted path of non-empty segments without surrounding spaces ("data.items.0.ok"). */
export function validJsonPath(path: string): boolean {
  if (!path || new TextEncoder().encode(path).length > 200 || hiddenCharacter.test(path)) return false;
  return path.split(".").every((segment) => segment.trim() !== "" && segment === segment.trim());
}

/**
 * A message for a pattern RE2 certainly refuses, or undefined. Other differences between
 * RE2 and the browser's expressions are left to the server, which reports them on save.
 */
export function patternProblem(pattern: string): string | undefined {
  const source = pattern.trim();
  if (!source) return undefined;
  if (new TextEncoder().encode(source).length > 200)
    return "형식 정규식은 200바이트(영문 200자) 이하로 입력하세요.";
  if (/\(\?<?[=!]/u.test(source)) return "RE2 정규식은 앞뒤 보기((?=, (?!, (?<=, (?<!)를 지원하지 않습니다.";
  if (/(?:^|[^\\])(?:\\\\)*\\[1-9]/u.test(source)) return "RE2 정규식은 역참조(\\1 등)를 지원하지 않습니다.";
  return undefined;
}

/** A message when the check URL is not an absolute http(s) address, or undefined. */
export function urlProblem(url: string): string | undefined {
  const trimmed = url.trim();
  if (!trimmed) return "확인 URL을 입력하세요.";
  if (trimmed.length > 2048 || /\s/u.test(trimmed) || hiddenCharacter.test(trimmed))
    return "확인 URL에는 공백·제어 문자를 쓸 수 없고 2,048자를 넘을 수 없습니다.";
  let parsed: URL;
  try {
    parsed = new URL(trimmed.replaceAll("{sr}", "SR"));
  } catch {
    return "http:// 또는 https:// 로 시작하는 전체 주소를 입력하세요.";
  }
  if (parsed.protocol !== "http:" && parsed.protocol !== "https:")
    return "http 또는 https 주소만 쓸 수 있습니다.";
  if (!parsed.host) return "호스트가 있는 전체 주소를 입력하세요.";
  if (parsed.username || parsed.password)
    return "주소에 계정·비밀번호를 넣지 말고 아래 '인증'에 키를 저장하세요.";
  if (trimmed.includes("#")) return "확인 URL에 # 조각을 쓸 수 없습니다.";
  return undefined;
}

function textProblem(name: string, value: string, min: number, max: number): string | undefined {
  const length = characters(value);
  if (length < min) return `${name}을(를) 입력하세요.`;
  if (length > max) return `${name}은(는) ${max}자 이하로 입력하세요.`;
  if (hiddenCharacter.test(value)) return `${name}에 제어 문자나 보이지 않는 문자를 쓸 수 없습니다.`;
  return undefined;
}

export type DraftErrors = Readonly<Record<string, string>>;

/** What the server validates, checked before sending (keys are input paths). */
export function validateDraft(draft: ItsmSrDraft): DraftErrors {
  const errors: Record<string, string> = {};
  const set = (key: string, message: string | undefined): void => {
    if (message && !errors[key]) errors[key] = message;
  };
  // An empty label falls back to the server's default ("ITSM SR 번호").
  set("label", textProblem("입력란 이름", draft.label.trim(), 0, 40));
  set("placeholder", textProblem("입력 예시", draft.placeholder.trim(), 0, 80));
  set("helpText", textProblem("안내 문구", draft.helpText.trim(), 0, 300));
  set("pattern", patternProblem(draft.pattern));
  if (draft.routes.some((route) => !isRoute(route))) set("routes", "알 수 없는 발급 경로가 있습니다.");
  else if (draft.required && draft.routes.length === 0)
    set("routes", "SR을 필수로 하려면 발급 경로를 하나 이상 고르세요.");

  if (draft.verifyEnabled || draft.url.trim()) set("url", urlProblem(draft.url));
  if (draft.method !== "GET" && draft.method !== "POST") set("method", "GET 또는 POST를 고르세요.");
  const srParam = draft.srParam.trim();
  if (srParam && !srParamPattern.test(srParam))
    set("srParam", "매개변수 이름은 영문·숫자·_ . - 로 64자 이하입니다.");
  const timeout = timeoutNumber(draft.timeoutMs);
  if (!Number.isInteger(timeout) || timeout < 500 || timeout > 30_000)
    set("timeoutMs", "시간 제한은 500~30,000ms 사이의 정수로 입력하세요.");
  const resultPath = draft.resultPath.trim();
  if (resultPath && !validJsonPath(resultPath))
    set("resultPath", "경로는 점으로 이은 이름입니다. 예: result, data.items.0.ok");
  const messagePath = draft.messagePath.trim();
  if (messagePath && !validJsonPath(messagePath))
    set("messagePath", "경로는 점으로 이은 이름입니다. 예: message, data.reason");
  if (draft.onError !== "reject" && draft.onError !== "allow")
    set("onError", "연결할 수 없을 때의 처리를 고르세요.");

  const header = draft.authHeader.trim();
  if (header && (!headerNamePattern.test(header) || reservedHeaders.has(header.toLowerCase())))
    set(
      "authHeader",
      "헤더 이름은 영문·숫자·- 로 64자 이하이고, Host·Content-Type 같은 헤더는 쓸 수 없습니다.",
    );
  if (!schemePattern.test(draft.authScheme.trim()))
    set("authScheme", "앞에 붙일 말(Bearer 등)은 영문·숫자·_ . - 로 32자 이하입니다.");
  const newKey = draft.authKey.trim();
  if (draft.authKeyAction === "replace") {
    if (!newKey) set("authKey", "새 인증 키를 입력하거나 교체를 취소하세요.");
    else if (characters(newKey) > 4096 || hiddenCharacter.test(newKey))
      set("authKey", "인증 키는 4,096자 이하이고 줄바꿈·제어 문자가 없어야 합니다.");
    else if (/[*•]{3,}/u.test(newKey))
      set("authKey", "가려진 값은 키로 저장할 수 없습니다. 실제 키를 입력하세요.");
  }
  const keyAvailable =
    (draft.authKeySet && draft.authKeyAction === "keep") ||
    (draft.authKeyAction === "replace" && newKey !== "");
  if (draft.verifyEnabled && draft.authEnabled && !keyAvailable)
    set("authKey", "인증을 켜려면 인증 키를 입력하세요.");
  if (draft.authEnabled && storedKeyHostChanged(draft))
    set(
      "authKey",
      "확인 URL의 호스트가 바뀌었습니다. 저장된 인증 키는 원래 호스트에만 보내므로 새 주소에 보낼 키를 다시 입력하세요.",
    );

  if (draft.fields.length > maxSrFields) set("fields", `반환 필드는 ${maxSrFields}개까지 둘 수 있습니다.`);
  const keys = new Set<string>();
  const applies = new Set<string>();
  draft.fields.forEach((field, index) => {
    const at = (name: string) => `fields.${index}.${name}`;
    const key = field.key.trim();
    if (!fieldKeyPattern.test(key))
      set(at("key"), "키는 영문 소문자로 시작하고 소문자·숫자·_ 로 40자 이하입니다.");
    else if (keys.has(key)) set(at("key"), "다른 필드와 같은 키입니다.");
    keys.add(key);
    set(at("label"), textProblem("이름", field.label.trim(), 1, 40));
    const path = field.path.trim();
    if (!path) set(at("path"), "응답 경로를 입력하세요.");
    else if (!validJsonPath(path)) set(at("path"), "경로는 점으로 이은 이름입니다. 예: data.purpose");
    if (!isFieldType(field.type)) set(at("type"), "형식을 고르세요.");
    if (!isApplyTarget(field.apply)) set(at("apply"), "적용 대상을 고르세요.");
    else if (!applyAccepts(field.apply, field.type))
      set(
        at("apply"),
        `${srApplyLabels[field.apply]}에는 ${srApplyTypes[field.apply]
          .map((type) => srFieldTypeLabels[type])
          .join("·")} 형식만 쓸 수 있습니다.`,
      );
    else if (field.apply !== "none") {
      if (applies.has(field.apply)) set(at("apply"), "다른 필드가 이미 이 대상에 적용합니다.");
      else if (
        (field.apply === "expires_at" && applies.has("expires_in_days")) ||
        (field.apply === "expires_in_days" && applies.has("expires_at"))
      )
        set(at("apply"), "만료일과 만료 일수는 함께 쓸 수 없습니다.");
      applies.add(field.apply);
    }
    const rows = field.valueMap.filter((row) => row.from.trim() || row.to.trim());
    if (rows.length > 0) {
      if (!valueMapTypes.includes(field.type as SrFieldType))
        set(at("valueMap"), "값 매핑은 문자열·목록 형식에서만 씁니다. 행을 지우거나 형식을 바꾸세요.");
      else if (rows.length > 100) set(at("valueMap"), "값 매핑은 100개까지입니다.");
      const seen = new Set<string>();
      for (const row of rows) {
        const from = row.from.trim();
        if (!from) set(at("valueMap"), "값 매핑의 ITSM 값을 입력하세요.");
        else if (seen.has(from)) set(at("valueMap"), `ITSM 값 '${from}'이(가) 두 번 있습니다.`);
        else if (
          characters(from) > 200 ||
          characters(row.to.trim()) > 200 ||
          hiddenCharacter.test(from + row.to)
        )
          set(at("valueMap"), "값 매핑 항목은 200자 이하이고 제어 문자가 없어야 합니다.");
        seen.add(from);
      }
    }
  });
  return errors;
}

/** Why a connection test cannot run with this draft (the server validates the whole draft). */
export function testProblems(draft: ItsmSrDraft, errors: DraftErrors): string[] {
  const problems = [...new Set(Object.values(errors))];
  if (!draft.url.trim() && !errors.url) problems.unshift("확인 URL을 입력해야 시험할 수 있습니다.");
  return problems;
}

/** The example request the screen shows for a check URL. */
export function exampleRequest(draft: ItsmSrDraft, sr = "SR-2026-000123"): string {
  const url = draft.url.trim() || "https://itsm.example.com/api/sr/check";
  const param = draft.srParam.trim() || "sr_id";
  if (draft.method === "POST") {
    const body: Record<string, string> = { [param]: sr };
    if (draft.sendRequester) {
      body.requester_id = "usr_…";
      body.requester_email = "user@example.com";
      body.key_name = "키 이름";
      body.route = "self_service";
    }
    return `POST ${url.replaceAll("{sr}", encodeURIComponent(sr))}\n${JSON.stringify(body)}`;
  }
  if (url.includes("{sr}")) {
    const filled = url.replaceAll("{sr}", encodeURIComponent(sr));
    return `GET ${draft.sendRequester ? `${filled}${filled.includes("?") ? "&" : "?"}requester_id=…&requester_email=…&key_name=…&route=…` : filled}`;
  }
  const query = new URLSearchParams({ [param]: sr });
  const extra = draft.sendRequester ? "&requester_id=…&requester_email=…&key_name=…&route=…" : "";
  return `GET ${url}${url.includes("?") ? "&" : "?"}${query.toString()}${extra}`;
}
