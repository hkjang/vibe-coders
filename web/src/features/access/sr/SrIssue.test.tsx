import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";

import { MeKeysTab } from "@/features/access/me/MeKeysTab";
import { ApiKeysTab } from "@/features/access/users/ApiKeysTab";
import { AppError } from "@/shared/api/error";
import { FeatureAccessContext } from "@/shared/feature-access/context";
import { mockApi, type ApiHandler } from "@/test/api";
import { renderScreen } from "@/test/render";

import { keySrRecord } from "./sr-model";
import { srErrorMessage } from "./sr-errors";
import { srAppliedItems } from "./sr-format";
import { adminSrRoute, srNumberError, srRequiredOn } from "./sr-rules";

vi.mock("@/app/auth/AuthProvider", async () => {
  const { testAuth } = await import("@/test/auth");
  return {
    useAuth: () => testAuth({ role: "admin", scopes: ["admin:read", "admin:write", "chat:completion"] }),
  };
});
vi.mock("sonner", () => ({ toast: { success: vi.fn(), error: vi.fn(), info: vi.fn(), warning: vi.fn() } }));
afterEach(() => vi.restoreAllMocks());

const policy = (changes: Record<string, unknown> = {}) => ({
  required: true,
  required_routes: ["self_service", "service_account"],
  label: "ITSM SR 번호",
  placeholder: "예: SR-2026-000123",
  help_text: "ITSM 포털에서 승인된 SR 번호를 입력하세요.",
  pattern: "^SR-\\d+$",
  verify_enabled: true,
  unique_active: true,
  fields: [{ key: "purpose", label: "활용 목적", apply: "none" }],
  ...changes,
});

const checkResult = (changes: Record<string, unknown> = {}) => ({
  sr_number: "SR-1",
  outcome: "verified",
  issuable: true,
  status: "verified",
  message: "",
  fields: [
    { key: "purpose", label: "활용 목적", value: "고객 상담 요약", apply: "none", error: "" },
    { key: "tokens", label: "월 토큰", value: "5000000", apply: "monthly_tokens", error: "" },
  ],
  applied: { monthly_tokens: 5_000_000, scopes: ["chat:completion"], expires_at: "2027-03-31T14:59:59Z" },
  ...changes,
});

/** Responses go through the endpoint's schema, as the real client does. */
const parsed =
  (value: () => unknown): ApiHandler =>
  (_options, endpoint) =>
    endpoint.schema.parse(value());

const coded = (status: number, code: string, message = code) =>
  new AppError(message, { kind: status === 403 ? "permission" : "http", status, code, requestId: "req_sr" });

function openAdmin(handlers: Readonly<Record<string, ApiHandler>>) {
  const api = mockApi(handlers);
  renderScreen(
    <FeatureAccessContext.Provider value={{ featureId: "access.users", readOnly: false, permitted: true }}>
      <ApiKeysTab canWrite isSuperAdmin writeDeniedReason="" />
    </FeatureAccessContext.Provider>,
  );
  return api;
}

function openMe(handlers: Readonly<Record<string, ApiHandler>>) {
  const api = mockApi({
    "GET /me/sessions": () => ({ current_session_id: "", sessions: [] }),
    ...handlers,
  });
  renderScreen(
    <FeatureAccessContext.Provider value={{ featureId: "me.home", readOnly: false, permitted: true }}>
      <MeKeysTab />
    </FeatureAccessContext.Provider>,
  );
  return api;
}

async function openAdminDialog() {
  await userEvent.click(await screen.findByRole("button", { name: "키 발급" }));
  return within(await screen.findByRole("dialog", { name: "API 키 발급" }));
}

describe("SR 모델", () => {
  it("관리자 폼은 역할·서비스 계정·관리자 토큰으로 발급 경로를 정한다", () => {
    expect(adminSrRoute({ role: "" })).toBe("admin_console");
    expect(adminSrRoute({ role: "service_account" })).toBe("service_account");
    expect(adminSrRoute({ role: "", serviceAccountId: "sa_1" })).toBe("service_account");
    expect(adminSrRoute({ role: "", serviceAccountId: "sa_1", userId: "usr_1" })).toBe("admin_console");
    expect(adminSrRoute({ role: "developer", adminToken: true })).toBe("api");
    expect(srRequiredOn(undefined, "admin_console")).toBe(false);
    expect(srRequiredOn(policy() as never, "admin_console")).toBe(false);
    expect(srRequiredOn(policy() as never, "service_account")).toBe(true);
  });

  it("SR 번호의 길이·문자·형식을 서버 규칙대로 미리 확인한다", () => {
    const rules = policy() as never;
    expect(srNumberError("", rules, true)).toMatch(/입력해야 합니다/u);
    expect(srNumberError("", rules, false)).toBeUndefined();
    expect(srNumberError("SR 1", rules, false)).toMatch(/- _ \. \/ # :/u);
    expect(srNumberError(`SR-${"1".repeat(64)}`, rules, false)).toMatch(/64자 이하/u);
    expect(srNumberError("XX-1", rules, false)).toBe(
      "ITSM SR 번호: 형식이 맞지 않습니다. (예: SR-2026-000123)",
    );
    expect(srNumberError(" SR-12 ", rules, true)).toBeUndefined();
    // A pattern the browser cannot read the same way is left to the server.
    expect(srNumberError("anything", policy({ pattern: "\\pL+" }) as never, false)).toBeUndefined();
    expect(srNumberError("sr-1", policy({ pattern: "(?i)^SR-\\d+$" }) as never, false)).toBeUndefined();
    expect(srNumberError("anything", undefined, true)).toBeUndefined();
  });

  it("모든 SR 오류 코드를 한국어 안내로 바꾸고, ITSM 거절 사유는 함께 보여 준다", () => {
    const cases: Array<[number, string, RegExp]> = [
      [400, "sr_required", /입력해야 키를 발급/u],
      [400, "sr_invalid_format", /형식이 맞지 않습니다/u],
      [409, "sr_in_use", /활성 키를 하나만/u],
      [403, "sr_rejected", /승인하지 않아/u],
      [422, "sr_field_missing", /꼭 있어야 하는 값/u],
      [422, "sr_field_invalid", /적용할 수 없어/u],
      [502, "sr_check_invalid_response", /응답을 읽을 수 없어/u],
      [503, "sr_check_unavailable", /연결하지 못해/u],
      [503, "sr_config_incomplete", /설정이 끝나지 않아/u],
      [429, "sr_check_rate_limited", /너무 자주/u],
      [503, "sr_config_unavailable", /확인하지 못해/u],
      [403, "sr_scope_exceeded", /허용한 API 범위를 넘을 수 없습니다/u],
    ];
    for (const [status, code, message] of cases)
      expect(srErrorMessage(coded(status, code), "실패")).toMatch(message);
    expect(srErrorMessage(coded(403, "sr_rejected", "예산 승인 전입니다"), "실패")).toBe(
      "ITSM이 이 SR을 승인하지 않아 키를 발급하지 않았습니다. ITSM 사유: 예산 승인 전입니다",
    );
    // Other codes keep the console's usual message.
    expect(srErrorMessage(coded(403, "scope_denied"), "실패")).toBe("이 작업을 수행할 권한이 없습니다.");
  });

  it("적용 값은 정한 순서로, 0과 빈 값은 빼고 보여 준다", () => {
    expect(
      srAppliedItems({
        rpm: 60,
        daily_tokens: 0,
        monthly_krw: 300_000,
        allowed_models: [],
        scopes: ["models:read"],
      }),
    ).toEqual([
      { key: "rpm", label: "분당 요청 수(RPM)", value: "60회" },
      { key: "monthly_krw", label: "월 금액 한도", value: "₩300,000" },
      { key: "scopes", label: "권한 범위", value: "모델 조회 (models:read)" },
    ]);
    expect(keySrRecord({ sr_number: "" })).toBeUndefined();
    expect(keySrRecord({ sr_number: "", sr_status: "" })?.status).toBe("");
  });
});

describe("관리자 키 발급의 SR", () => {
  it("서비스 계정 역할일 때만 필수로 표시하고, 비우면 발급하지 않으며, 입력한 SR을 보낸다", async () => {
    const user = userEvent.setup();
    const api = openAdmin({
      "GET /admin/api-keys": parsed(() => ({ api_keys: [], sr_policy: policy() })),
      "POST /admin/api-keys": parsed(() => ({
        api_key: { id: "key_new", name: "배치" },
        secret: "vc_sk_test_issued",
        sr: {
          number: "SR-7",
          status: "verified",
          checked_at: "2026-12-07T10:00:00Z",
          fields: [{ key: "purpose", label: "활용 목적", value: "야간 배치" }],
          applied: { rpm: 30 },
          message: "",
        },
      })),
    });
    const dialog = await openAdminDialog();
    const sr = dialog.getByRole("textbox", { name: "ITSM SR 번호" });
    expect(sr).not.toHaveAttribute("aria-required");
    expect(sr).toHaveAttribute("placeholder", "예: SR-2026-000123");
    expect(
      dialog.getByText(/ITSM 포털에서 승인된 SR 번호를 입력하세요\. 비워 두면 SR 없이 발급합니다\./u),
    ).toBeInTheDocument();

    await user.type(dialog.getByRole("textbox", { name: "이름" }), "배치");
    await user.type(dialog.getByRole("textbox", { name: "역할" }), "service_account");
    expect(sr).toHaveAttribute("aria-required", "true");
    await user.click(dialog.getByRole("button", { name: "발급" }));
    expect(await dialog.findByText("ITSM SR 번호: 키를 발급하려면 입력해야 합니다.")).toBeInTheDocument();
    expect(api.bodies("POST /admin/api-keys")).toHaveLength(0);

    await user.type(sr, "SR-7");
    await user.click(dialog.getByRole("button", { name: "발급" }));
    await waitFor(() => expect(api.bodies("POST /admin/api-keys")).toHaveLength(1));
    expect(api.bodies("POST /admin/api-keys")[0]).toEqual({
      name: "배치",
      role: "service_account",
      sr_number: "SR-7",
    });
    const secret = within(await screen.findByRole("dialog", { name: "발급된 비밀값" }));
    const issued = within(secret.getByRole("region", { name: "이 키의 ITSM SR" }));
    expect(issued.getByText("SR-7")).toBeInTheDocument();
    expect(issued.getByText("ITSM 확인됨")).toBeInTheDocument();
    // The values load with the SR view, after the secret is already on screen.
    expect(await issued.findByText("야간 배치")).toBeInTheDocument();
    expect(issued.getByText("30회")).toBeInTheDocument();
  });

  it("'SR 확인'은 발급 없이 결과 카드를 보여 주고, SR을 바꾸면 지난 결과를 감춘다", async () => {
    const user = userEvent.setup();
    const api = openAdmin({
      "GET /admin/api-keys": parsed(() => ({ api_keys: [], sr_policy: policy() })),
      "POST /admin/api-keys/sr-check": parsed(() =>
        checkResult({
          outcome: "rejected",
          issuable: false,
          status: "",
          message: "예산 승인 전입니다",
          fields: [],
          applied: {},
        }),
      ),
    });
    const dialog = await openAdminDialog();
    const sr = dialog.getByRole("textbox", { name: "ITSM SR 번호" });
    await user.click(dialog.getByRole("button", { name: "SR 확인" }));
    expect(await dialog.findByText("ITSM SR 번호: 키를 발급하려면 입력해야 합니다.")).toBeInTheDocument();
    expect(api.bodies("POST /admin/api-keys/sr-check")).toHaveLength(0);

    await user.type(sr, "SR-1");
    await user.type(dialog.getByRole("textbox", { name: "이름" }), "검토");
    await user.click(dialog.getByRole("button", { name: "SR 확인" }));
    expect(await dialog.findByText("SR 확인 결과: 거절")).toBeInTheDocument();
    expect(api.bodies("POST /admin/api-keys/sr-check")).toEqual([{ sr_number: "SR-1", name: "검토" }]);
    expect(dialog.getByText("이 SR로는 키를 발급할 수 없습니다.")).toBeInTheDocument();
    expect(dialog.getByText("예산 승인 전입니다")).toBeInTheDocument();
    expect(api.bodies("POST /admin/api-keys")).toHaveLength(0);

    await user.type(sr, "0");
    expect(dialog.queryByText("SR 확인 결과: 거절")).not.toBeInTheDocument();
  });

  it("발급 거절 코드를 알기 쉬운 안내로 보여 준다", async () => {
    const user = userEvent.setup();
    openAdmin({
      "GET /admin/api-keys": parsed(() => ({ api_keys: [], sr_policy: policy() })),
      "POST /admin/api-keys": () => {
        throw coded(403, "sr_rejected", "예산 승인 전입니다");
      },
    });
    const dialog = await openAdminDialog();
    await user.type(dialog.getByRole("textbox", { name: "이름" }), "거절될 키");
    await user.type(dialog.getByRole("textbox", { name: "ITSM SR 번호" }), "SR-9");
    await user.click(dialog.getByRole("button", { name: "발급" }));
    expect(
      await dialog.findByText(
        /ITSM이 이 SR을 승인하지 않아 키를 발급하지 않았습니다\. ITSM 사유: 예산 승인 전입니다/u,
      ),
    ).toBeInTheDocument();
  });

  it("sr_policy 가 없는 이전 서버에서는 예전처럼 SR 입력 없이 발급한다", async () => {
    const user = userEvent.setup();
    const api = openAdmin({
      "GET /admin/api-keys": parsed(() => ({ api_keys: [] })),
      "POST /admin/api-keys": parsed(() => ({ api_key: { id: "key_new" }, secret: "vc_sk_test_issued" })),
    });
    const dialog = await openAdminDialog();
    expect(dialog.queryByRole("textbox", { name: /SR/u })).not.toBeInTheDocument();
    expect(dialog.queryByRole("button", { name: "SR 확인" })).not.toBeInTheDocument();
    await user.type(dialog.getByRole("textbox", { name: "이름" }), "예전 키");
    await user.click(dialog.getByRole("button", { name: "발급" }));
    await waitFor(() => expect(api.bodies("POST /admin/api-keys")).toEqual([{ name: "예전 키" }]));
    expect(screen.queryByRole("columnheader", { name: /ITSM SR/u })).not.toBeInTheDocument();
  });

  it("키 목록에 SR 열을 보여 주고 SR 번호로 검색한다", async () => {
    const user = userEvent.setup();
    openAdmin({
      "GET /admin/api-keys": parsed(() => ({
        api_keys: [
          {
            id: "key_a",
            name: "상담 요약",
            status: "active",
            sr_number: "SR-100",
            sr_status: "verified",
            sr_checked_at: "",
          },
          {
            id: "key_b",
            name: "야간 배치",
            status: "active",
            sr_number: "",
            sr_status: "",
            sr_checked_at: "",
          },
        ],
        sr_policy: policy(),
      })),
    });
    expect(await screen.findByRole("columnheader", { name: /ITSM SR/u })).toBeInTheDocument();
    expect(screen.getByText("SR-100")).toBeInTheDocument();
    expect(screen.getByText("SR 없음")).toBeInTheDocument();
    await user.type(screen.getByPlaceholderText(/SR 번호/u), "SR-100");
    expect(screen.getByText("상담 요약")).toBeInTheDocument();
    expect(screen.queryByText("야간 배치")).not.toBeInTheDocument();
  });
});

describe("내 키 발급의 SR", () => {
  const keys = (changes: Record<string, unknown> = {}) => ({
    role: "developer",
    grantable_scopes: ["chat:completion"],
    api_keys: [],
    sr_policy: policy(),
    ...changes,
  });

  it("필수 표시·SR 확인·발급 요청·결과 표시를 셀프 서비스 경로로 한다", async () => {
    const user = userEvent.setup();
    const api = openMe({
      "GET /me/keys": parsed(() => keys()),
      "POST /me/keys/sr-check": parsed(() => checkResult()),
      "POST /me/keys": parsed(() => ({ api_key: { id: "key_me" }, secret: "vc_sk_test_mine", sr: null })),
    });
    await user.click(await screen.findByRole("button", { name: "키 발급" }));
    const dialog = within(await screen.findByRole("dialog", { name: "키 발급" }));
    const sr = dialog.getByRole("textbox", { name: "ITSM SR 번호" });
    expect(sr).toHaveAttribute("aria-required", "true");
    await user.type(dialog.getByRole("textbox", { name: "키 이름" }), "노트북");
    await user.click(dialog.getByRole("button", { name: "발급" }));
    expect(await dialog.findByText("ITSM SR 번호: 키를 발급하려면 입력해야 합니다.")).toBeInTheDocument();
    expect(api.bodies("POST /me/keys")).toHaveLength(0);

    await user.type(sr, "SR-1");
    await user.click(dialog.getByRole("checkbox", { name: /대화 생성/u }));
    await user.click(dialog.getByRole("button", { name: "SR 확인" }));
    expect(await dialog.findByText("SR 확인 결과: 확인됨")).toBeInTheDocument();
    expect(api.bodies("POST /me/keys/sr-check")).toEqual([
      { sr_number: "SR-1", name: "노트북", scopes: ["chat:completion"] },
    ]);
    expect(dialog.getByText("이 SR로 키를 발급할 수 있습니다.")).toBeInTheDocument();
    expect(dialog.getByText("고객 상담 요약")).toBeInTheDocument();
    expect(dialog.getByText("5,000,000토큰")).toBeInTheDocument();
    expect(dialog.getByText("대화 생성 (chat:completion)")).toBeInTheDocument();
    expect(dialog.getByText(/발급하면 키에 ‘ITSM 확인됨’로 기록됩니다/u)).toBeInTheDocument();

    await user.click(dialog.getByRole("button", { name: "발급" }));
    await waitFor(() => expect(api.bodies("POST /me/keys")).toHaveLength(1));
    expect(api.bodies("POST /me/keys")[0]).toEqual({
      name: "노트북",
      scopes: ["chat:completion"],
      sr_number: "SR-1",
    });
  });

  it("이미 쓰는 SR이면 같은 SR로 활성 키를 하나만 둔다고 알려 준다", async () => {
    const user = userEvent.setup();
    openMe({
      "GET /me/keys": parsed(() => keys()),
      "POST /me/keys": () => {
        throw coded(409, "sr_in_use");
      },
    });
    await user.click(await screen.findByRole("button", { name: "키 발급" }));
    const dialog = within(await screen.findByRole("dialog", { name: "키 발급" }));
    await user.type(dialog.getByRole("textbox", { name: "키 이름" }), "두 번째");
    await user.type(dialog.getByRole("textbox", { name: "ITSM SR 번호" }), "SR-1");
    await user.click(dialog.getByRole("button", { name: "발급" }));
    expect(await dialog.findByText(/같은 SR로는 활성 키를 하나만 둘 수 있으니/u)).toBeInTheDocument();
  });

  it("선택 입력이면 비워도 발급하고, 이전 서버면 SR 입력이 없다", async () => {
    const user = userEvent.setup();
    const api = openMe({
      "GET /me/keys": parsed(() => keys({ sr_policy: policy({ required: false, required_routes: [] }) })),
      "POST /me/keys": parsed(() => ({ api_key: { id: "key_me" }, secret: "vc_sk_test_mine", sr: null })),
    });
    await user.click(await screen.findByRole("button", { name: "키 발급" }));
    const dialog = within(await screen.findByRole("dialog", { name: "키 발급" }));
    expect(dialog.getByRole("textbox", { name: "ITSM SR 번호" })).not.toHaveAttribute("aria-required");
    await user.type(dialog.getByRole("textbox", { name: "키 이름" }), "선택");
    await user.click(dialog.getByRole("button", { name: "발급" }));
    await waitFor(() => expect(api.bodies("POST /me/keys")).toEqual([{ name: "선택" }]));
  });

  it("내 키 목록에 SR 번호·상태·확인 시각·받은 값을 보여 주고, 이전 키는 SR 없음으로 읽는다", async () => {
    openMe({
      "GET /me/keys": parsed(() =>
        keys({
          api_keys: [
            {
              id: "key_sr",
              name: "상담 요약 키",
              status: "active",
              sr_number: "SR-2026-000123",
              sr_status: "check_unavailable",
              sr_checked_at: "2026-12-07T01:00:00Z",
              sr_fields: [{ key: "purpose", label: "활용 목적", value: "고객 상담 요약" }],
              sr_applied: { monthly_tokens: 5_000_000 },
            },
            {
              id: "key_plain",
              name: "예전 키",
              status: "active",
              sr_number: "",
              sr_status: "",
              sr_checked_at: "",
            },
          ],
        }),
      ),
    });
    const item = (await screen.findByText("상담 요약 키")).closest("li") as HTMLElement;
    expect(within(item).getByText("SR-2026-000123")).toBeInTheDocument();
    expect(within(item).getByText("ITSM 연결 불가로 확인 없이 발급")).toBeInTheDocument();
    expect(within(item).getByText(/확인 2026/u)).toBeInTheDocument();
    // The values stay behind the disclosure (and out of the page's bundle) until opened.
    expect(within(item).queryByText("고객 상담 요약")).not.toBeInTheDocument();
    await userEvent.click(within(item).getByText("SR에서 받은 값 보기"));
    expect(await within(item).findByText("고객 상담 요약")).toBeInTheDocument();
    expect(within(item).getByText("5,000,000토큰")).toBeInTheDocument();
    const plain = screen.getByText("예전 키").closest("li") as HTMLElement;
    expect(within(plain).getByText("SR 없음")).toBeInTheDocument();
  });
});
