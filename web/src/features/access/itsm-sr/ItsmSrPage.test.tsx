import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { renderConsole } from "@/features/console/docs/console-test-support";
import { itsmSrConfigSchema, type ItsmSrConfig } from "@/shared/api/domains/itsm-sr.schemas";
import { AppError } from "@/shared/api/error";
import { mockApi, type ApiHandler } from "@/test/api";

import { ItsmSrPage } from "./ItsmSrPage";
import {
  authKeyBody,
  configFromDraft,
  draftFromConfig,
  emptyField,
  exampleRequest,
  validateDraft,
  type ItsmSrDraft,
} from "./itsm-sr-model";

const auth = vi.hoisted(() => ({ role: "admin", scopes: ["admin:read", "admin:write"] }));
vi.mock("@/app/auth/AuthProvider", async () => {
  const { testAuth } = await import("@/test/auth");
  return { useAuth: () => testAuth({ role: auth.role, scopes: auth.scopes }) };
});
const toast = vi.hoisted(() => ({ success: vi.fn(), error: vi.fn(), info: vi.fn(), warning: vi.fn() }));
vi.mock("@/shared/notifications/toast", () => ({ toast }));

const savedConfig = (changes: Record<string, unknown> = {}): ItsmSrConfig =>
  itsmSrConfigSchema.parse({
    required: true,
    routes: ["admin_console", "self_service", "service_account", "api"],
    label: "ITSM SR 번호",
    placeholder: "예: SR-2026-000123",
    help_text: "",
    pattern: "",
    unique_active: false,
    verify: {
      enabled: true,
      url: "https://itsm.example.com/api/sr/check",
      method: "GET",
      sr_param: "sr_id",
      send_requester: false,
      timeout_ms: 5000,
      result_path: "result",
      message_path: "message",
      on_error: "reject",
      auth: { enabled: true, header: "Authorization", scheme: "Bearer", key_set: true },
    },
    fields: [
      {
        key: "purpose",
        label: "활용 목적",
        path: "data.purpose",
        type: "string",
        required: true,
        apply: "none",
      },
      {
        key: "rpm",
        label: "분당 호출 한도",
        path: "data.rpm",
        type: "number",
        required: false,
        apply: "rpm",
      },
    ],
    ...changes,
  });

const state = (config = savedConfig(), version = 3) => ({
  config,
  version,
  source: "db",
  updated_by: "admin@example.com",
  updated_at: "2026-12-07T10:00:00Z",
});

/** Responses go through the endpoint's schema, as the real client does. */
const parsed =
  (value: () => unknown): ApiHandler =>
  (_options, endpoint) =>
    endpoint.schema.parse(value());

function open(extra: Readonly<Record<string, ApiHandler>> = {}, readOnly = false) {
  const api = mockApi({
    "GET /admin/itsm-sr/config": parsed(() => state()),
    ...extra,
  });
  renderConsole(<ItsmSrPage />, "access.itsm_sr", { route: "/access/itsm-sr", readOnly });
  return api;
}

beforeEach(() => {
  auth.role = "admin";
  auth.scopes = ["admin:read", "admin:write"];
});

const baseDraft = (changes: Partial<ItsmSrDraft> = {}): ItsmSrDraft => ({
  ...draftFromConfig(savedConfig()),
  ...changes,
});

describe("ITSM SR 설정 모델", () => {
  it("저장된 설정을 그대로 되돌려 보내고, 인증 키는 바꿀 때만 보낸다", () => {
    const draft = baseDraft();
    expect(validateDraft(draft)).toEqual({});
    const config = configFromDraft(draft);
    expect(config).not.toHaveProperty("verify.auth.key_set");
    expect(config.fields[0]).toEqual({
      key: "purpose",
      label: "활용 목적",
      path: "data.purpose",
      type: "string",
      required: true,
      apply: "none",
    });
    expect(authKeyBody(draft)).toEqual({});
    expect(authKeyBody({ ...draft, authKeyAction: "clear" })).toEqual({ auth_key: "" });
    expect(authKeyBody({ ...draft, authKeyAction: "replace", authKey: " new-key " })).toEqual({
      auth_key: "new-key",
    });
  });

  it("서버가 거절할 반환 필드를 미리 알려 준다", () => {
    const field = (changes: Partial<ReturnType<typeof emptyField>>) => ({
      ...emptyField(),
      label: "이름",
      path: "data.value",
      ...changes,
    });
    const errors = validateDraft(
      baseDraft({
        fields: [
          field({ key: "Purpose" }),
          field({ key: "dup" }),
          field({ key: "dup" }),
          field({ key: "limit", type: "string", apply: "rpm" }),
          field({ key: "rate", type: "number", apply: "rpm" }),
          field({ key: "rate_two", type: "number", apply: "rpm" }),
          field({ key: "scopes", type: "string", apply: "scopes" }),
          field({ key: "long", label: "가".repeat(41) }),
          field({ key: "bad_path", path: "data..x" }),
          field({ key: "until", type: "string", apply: "expires_at" }),
          field({ key: "days", type: "number", apply: "expires_in_days" }),
          field({ key: "mapped", type: "number", valueMap: [{ from: "a", to: "b" }] }),
        ],
      }),
    );
    expect(errors["fields.0.key"]).toMatch(/영문 소문자로 시작/u);
    expect(errors["fields.2.key"]).toBe("다른 필드와 같은 키입니다.");
    expect(errors["fields.3.apply"]).toMatch(/숫자 형식만/u);
    expect(errors["fields.4.apply"]).toBeUndefined();
    expect(errors["fields.5.apply"]).toBe("다른 필드가 이미 이 대상에 적용합니다.");
    expect(errors["fields.6.apply"]).toMatch(/목록 형식만/u);
    expect(errors["fields.7.label"]).toMatch(/40자 이하/u);
    expect(errors["fields.8.path"]).toMatch(/점으로 이은/u);
    expect(errors["fields.10.apply"]).toBe("만료일과 만료 일수는 함께 쓸 수 없습니다.");
    expect(errors["fields.11.valueMap"]).toMatch(/문자열·목록 형식에서만/u);
  });

  it("확인 URL·시간 제한·헤더·정규식을 서버 규칙대로 검사한다", () => {
    expect(validateDraft(baseDraft({ url: "ftp://itsm.example.com/x" })).url).toMatch(/http 또는 https/u);
    expect(validateDraft(baseDraft({ url: "itsm.example.com/check" })).url).toMatch(/전체 주소/u);
    expect(validateDraft(baseDraft({ url: "https://user:pw@itsm.example.com/x" })).url).toMatch(/계정/u);
    expect(validateDraft(baseDraft({ url: "https://itsm.example.com/sr/{sr}" })).url).toBeUndefined();
    expect(validateDraft(baseDraft({ verifyEnabled: true, url: "" })).url).toBe("확인 URL을 입력하세요.");
    expect(validateDraft(baseDraft({ timeoutMs: "100" })).timeoutMs).toMatch(/500~30,000ms/u);
    expect(validateDraft(baseDraft({ authHeader: "Host" })).authHeader).toMatch(/쓸 수 없습니다/u);
    expect(validateDraft(baseDraft({ srParam: "sr id" })).srParam).toMatch(/영문·숫자/u);
    expect(validateDraft(baseDraft({ pattern: "^(?=SR)" })).pattern).toMatch(/앞뒤 보기/u);
    expect(validateDraft(baseDraft({ pattern: "(?i)^sr-\\d+$" })).pattern).toBeUndefined();
    expect(validateDraft(baseDraft({ required: true, routes: [] })).routes).toMatch(/하나 이상/u);
    expect(validateDraft(baseDraft({ label: "가".repeat(41) })).label).toMatch(/40자 이하/u);
  });

  it("호스트를 바꾸면 저장된 인증 키 대신 새 키를 요구한다", () => {
    const moved = baseDraft({ url: "https://other.example.com/api/sr/check" });
    expect(validateDraft(moved).authKey).toMatch(/호스트가 바뀌었습니다/u);
    expect(validateDraft({ ...moved, authKeyAction: "replace", authKey: "k" }).authKey).toBeUndefined();
    expect(validateDraft({ ...moved, authEnabled: false }).authKey).toBeUndefined();
    // The same host on another path keeps the stored key.
    expect(validateDraft(baseDraft({ url: "https://itsm.example.com/v2/check" })).authKey).toBeUndefined();
    expect(validateDraft(baseDraft({ authKeyAction: "replace", authKey: "" })).authKey).toMatch(
      /새 인증 키/u,
    );
  });

  it("요청 예시를 GET 매개변수, {sr} 자리표시자, POST 본문으로 보여 준다", () => {
    expect(exampleRequest(baseDraft())).toBe(
      "GET https://itsm.example.com/api/sr/check?sr_id=SR-2026-000123",
    );
    expect(exampleRequest(baseDraft({ url: "https://itsm.example.com/sr/{sr}" }))).toBe(
      "GET https://itsm.example.com/sr/SR-2026-000123",
    );
    expect(exampleRequest(baseDraft({ method: "POST" }))).toBe(
      'POST https://itsm.example.com/api/sr/check\n{"sr_id":"SR-2026-000123"}',
    );
  });
});

describe("ITSM SR 연동 화면", () => {
  it("설정을 고쳐 읽은 버전으로 저장하고 config·expected_version만 보낸다", async () => {
    const user = userEvent.setup();
    const api = open({
      "PUT /admin/itsm-sr/config": parsed(() => state(savedConfig({ label: "서비스 요청 번호" }), 4)),
    });
    const label = await screen.findByRole("textbox", { name: "입력란 이름" });
    expect(screen.getByText("관리자가 저장한 설정")).toBeInTheDocument();
    const save = screen.getByRole("button", { name: "저장" });
    expect(save).toBeDisabled();
    await user.clear(label);
    await user.type(label, "서비스 요청 번호");
    expect(screen.getByText("저장하지 않은 변경사항이 있습니다.")).toBeInTheDocument();
    await user.click(save);
    await waitFor(() => expect(api.bodies("PUT /admin/itsm-sr/config")).toHaveLength(1));
    const body = api.bodies("PUT /admin/itsm-sr/config")[0] as Record<string, unknown>;
    expect(Object.keys(body).sort()).toEqual(["config", "expected_version"]);
    expect(body.expected_version).toBe(3);
    expect(body.config).toMatchObject({ label: "서비스 요청 번호", required: true });
    await waitFor(() => expect(screen.getByText("새 변경사항이 없습니다.")).toBeInTheDocument());
    expect(toast.success).toHaveBeenCalledWith("ITSM SR 설정을 저장했습니다(버전 4).");
  });

  it("다른 관리자가 먼저 저장하면(409) 초안을 지키고 최신 설정을 다시 불러오게 한다", async () => {
    const user = userEvent.setup();
    let version = 3;
    const api = open({
      "GET /admin/itsm-sr/config": parsed(() => state(savedConfig(), version)),
      "PUT /admin/itsm-sr/config": () => {
        version = 5;
        throw new AppError("changed", { kind: "http", status: 409, code: "itsm_sr_config_conflict" });
      },
    });
    const placeholder = await screen.findByRole("textbox", { name: "입력 예시" });
    await user.clear(placeholder);
    await user.type(placeholder, "SR-0000");
    await user.click(screen.getByRole("button", { name: "저장" }));
    expect(await screen.findByText("다른 관리자가 먼저 저장했습니다.")).toBeInTheDocument();
    expect(placeholder).toHaveValue("SR-0000");
    await user.click(screen.getByRole("button", { name: /최신 설정 불러오기/u }));
    await waitFor(() => expect(placeholder).toHaveValue("예: SR-2026-000123"));
    expect(api.calls.filter((call) => call.key === "GET /admin/itsm-sr/config").length).toBeGreaterThan(1);
    expect(screen.getByText("버전 5")).toBeInTheDocument();
  });

  it("저장된 인증 키는 보여 주지 않고, 교체·지우기만 보낸다", async () => {
    const user = userEvent.setup();
    const api = open({
      "PUT /admin/itsm-sr/config": parsed(() => state(savedConfig(), 4)),
    });
    expect(await screen.findByText("저장된 키 있음")).toBeInTheDocument();
    expect(screen.queryByLabelText("새 인증 키")).not.toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "키 교체" }));
    const key = screen.getByLabelText("새 인증 키");
    expect(key).toHaveAttribute("type", "password");
    await user.type(key, "itsm-token-1");
    await user.click(screen.getByRole("button", { name: "저장" }));
    await waitFor(() => expect(api.bodies("PUT /admin/itsm-sr/config")).toHaveLength(1));
    expect(api.bodies("PUT /admin/itsm-sr/config")[0]).toMatchObject({ auth_key: "itsm-token-1" });
    // The key leaves the browser with the save; the next draft holds none.
    await waitFor(() => expect(screen.queryByLabelText("새 인증 키")).not.toBeInTheDocument());
    expect(document.body.textContent).not.toContain("itsm-token-1");

    await user.click(screen.getByRole("switch", { name: "인증 헤더 붙이기" }));
    await user.click(screen.getByRole("button", { name: "키 지우기" }));
    expect(screen.getByText("저장하면 키를 지움")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "저장" }));
    await waitFor(() => expect(api.bodies("PUT /admin/itsm-sr/config")).toHaveLength(2));
    expect(api.bodies("PUT /admin/itsm-sr/config")[1]).toMatchObject({
      auth_key: "",
      config: { verify: { auth: { enabled: false } } },
    });
  });

  it("호스트를 바꾸면 저장 전에 인증 키를 다시 입력하게 한다", async () => {
    const user = userEvent.setup();
    const api = open();
    const url = await screen.findByRole("textbox", { name: "확인 URL" });
    await user.clear(url);
    await user.type(url, "https://itsm-new.example.com/check");
    expect(url).toHaveAccessibleDescription(/인증을 끈 채 저장하면 저장된 키가 지워집니다/u);
    expect(screen.getByText("확인 URL의 호스트가 바뀌었습니다.")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "저장" })).toBeDisabled();
    expect(api.bodies("PUT /admin/itsm-sr/config")).toHaveLength(0);
    // With authentication off, the save is allowed but drops the stored key: say so.
    await user.click(screen.getByRole("switch", { name: "인증 헤더 붙이기" }));
    expect(screen.getByText("저장하면 저장된 인증 키가 지워집니다.")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "저장" })).toBeEnabled();
  });

  it("잘못된 반환 필드는 칸마다 알려 주고 저장을 막는다", async () => {
    const user = userEvent.setup();
    open();
    await screen.findByRole("textbox", { name: "1번 필드 키" });
    await user.click(screen.getByRole("button", { name: /필드 추가/u }));
    await user.type(screen.getByRole("textbox", { name: "3번 필드 키" }), "9bad");
    const table = within(screen.getByRole("region", { name: "반환 필드 목록" }));
    expect(table.getAllByText("키는 영문 소문자로 시작하고 소문자·숫자·_ 로 40자 이하입니다.")).toHaveLength(
      1,
    );
    expect(screen.getByRole("textbox", { name: "3번 필드 키" })).toHaveAccessibleDescription(
      "키는 영문 소문자로 시작하고 소문자·숫자·_ 로 40자 이하입니다.",
    );
    // The connection test lists what keeps the draft from being tested.
    expect(screen.getByText("초안을 고쳐야 시험할 수 있습니다.")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "저장" })).toBeDisabled();
    expect(screen.getByText(/고칠 항목 \d+개가 있어 저장할 수 없습니다/u)).toBeInTheDocument();

    // A target lists only what the field's type can apply to.
    const apply = screen.getByRole("combobox", { name: "3번 필드 적용 대상" });
    const options = within(apply)
      .getAllByRole("option")
      .map((option) => option.textContent);
    expect(options).toEqual(["기록만 (적용 안 함)", "만료일(날짜·시각)"]);
    await user.selectOptions(screen.getByRole("combobox", { name: "3번 필드 형식" }), "number");
    const numberOptions = within(apply).getAllByRole("option");
    expect(numberOptions.find((option) => option.textContent?.startsWith("분당 요청 수"))).toBeDisabled();
  });

  it("'확인 없이 발급'을 고르면 위험을 분명히 알린다", async () => {
    const user = userEvent.setup();
    open();
    await user.selectOptions(
      await screen.findByRole("combobox", { name: "ITSM에 연결할 수 없을 때" }),
      "allow",
    );
    expect(screen.getByText("ITSM이 멈추면 확인하지 않은 SR로도 키가 발급됩니다.")).toBeInTheDocument();
  });

  it("연결 테스트는 결과·HTTP 상태·지연·요청 주소·반환 값·적용 값을 보여 주고, 초안이면 함께 보낸다", async () => {
    const user = userEvent.setup();
    const api = open({
      "POST /admin/itsm-sr/test": parsed(() => ({
        sr_number: "SR-1",
        outcome: "verified",
        issuable: true,
        status: "verified",
        message: "승인됨",
        fields: [
          { key: "purpose", label: "활용 목적", value: "고객 상담 요약", apply: "none", error: "" },
          { key: "rpm", label: "분당 호출 한도", value: "60", apply: "rpm", error: "" },
        ],
        applied: { rpm: 60, scopes: ["chat:completion"] },
        request_url: "https://itsm.example.com/api/sr/check?sr_id=SR-1",
        http_status: 200,
        latency_ms: 42,
        response_preview: '{"result":true}',
        detail: "",
      })),
    });
    const panel = within(
      (await screen.findByRole("heading", { name: "연결 테스트" })).closest("section") as HTMLElement,
    );
    await user.type(panel.getByRole("textbox", { name: "시험할 SR 번호" }), "SR-1");
    await user.click(panel.getByRole("button", { name: "연결 테스트" }));
    expect(await panel.findByText("SR 확인 결과: 확인됨")).toBeInTheDocument();
    expect(api.bodies("POST /admin/itsm-sr/test")).toEqual([{ sr_number: "SR-1" }]);
    expect(panel.getByText("200")).toBeInTheDocument();
    expect(panel.getByText("42ms")).toBeInTheDocument();
    expect(panel.getByText("https://itsm.example.com/api/sr/check?sr_id=SR-1")).toBeInTheDocument();
    expect(panel.getByText("고객 상담 요약")).toBeInTheDocument();
    expect(panel.getByText("60회")).toBeInTheDocument();
    expect(panel.getByText("대화 생성 (chat:completion)")).toBeInTheDocument();
    expect(panel.getByText('{"result":true}')).toBeInTheDocument();

    // An unsaved draft is what gets tested.
    await user.click(screen.getByRole("checkbox", { name: /요청자 정보도 보내기/u }));
    await user.click(panel.getByRole("button", { name: "연결 테스트" }));
    await waitFor(() => expect(api.bodies("POST /admin/itsm-sr/test")).toHaveLength(2));
    expect(api.bodies("POST /admin/itsm-sr/test")[1]).toMatchObject({
      sr_number: "SR-1",
      config: { verify: { send_requester: true } },
    });
  });

  it("admin:write 가 없으면(팀 관리자) 설정을 읽기만 하고 저장·시험할 수 없다", async () => {
    auth.role = "team_admin";
    auth.scopes = ["admin:read"];
    const api = open();
    const label = await screen.findByRole("textbox", { name: "입력란 이름" });
    expect(label).toBeDisabled();
    expect(screen.getByText("읽기 전용입니다.")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "저장" })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "연결 테스트" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "키 교체" })).toBeDisabled();
    expect(api.calls.every((call) => call.key.startsWith("GET "))).toBe(true);
  });
});
