import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { renderConsole } from "@/features/console/docs/console-test-support";
import { AppError } from "@/shared/api/error";
import { apiFailure, mockApi, type ApiHandler } from "@/test/api";

import { LimitsAdminPage } from "./LimitsAdminPage";
import { bodyForSections, changedSections, draftFromOwn, validateDraft } from "./limits-model";

const auth = vi.hoisted(() => ({ role: "admin", scopes: ["admin:read", "admin:write"] }));
vi.mock("@/app/auth/AuthProvider", async () => {
  const { testAuth } = await import("@/test/auth");
  return { useAuth: () => testAuth({ role: auth.role, scopes: auth.scopes }) };
});
const toast = vi.hoisted(() => ({ success: vi.fn(), error: vi.fn(), info: vi.fn(), warning: vi.fn() }));
vi.mock("@/shared/notifications/toast", () => ({ toast }));

const rate = (changes: Record<string, unknown> = {}) => ({
  rpm: 60,
  tpm: 0,
  rpm_source: "default",
  tpm_source: "default",
  user_rpm: 0,
  user_tpm: 0,
  inherited_rpm: 60,
  inherited_tpm: 0,
  override: null,
  current_rpm: 3,
  current_tpm: 120,
  throttled_24h: 0,
  ...changes,
});

const quota = (changes: Record<string, unknown> = {}) => ({
  id: "q_user_alice",
  scope: "user",
  scope_value: "usr_alice",
  scope_label: "alice@example.com",
  period: "monthly",
  limit_tokens: 0,
  limit_krw: 50_000,
  used_tokens: 1200,
  used_krw: 42_000,
  ratio: 0.84,
  resets_at: "2026-12-31T15:00:00Z",
  own: true,
  ...changes,
});

const userRow = (changes: Record<string, unknown> = {}) => ({
  user: {
    id: "usr_alice",
    email: "alice@example.com",
    name: "Alice",
    role: "developer",
    status: "active",
    team_id: "team_red",
    team_name: "Red",
  },
  key_count: 2,
  month_spend_krw: 42_000,
  quotas: [quota()],
  spend_ratio: 0.84,
  rate_limit: rate({
    rpm: 30,
    rpm_source: "user",
    user_rpm: 30,
    override: { rpm: 30, tpm: null, note: "" },
    throttled_24h: 4,
  }),
  ...changes,
});

const keyRow = (id: string, name: string) => ({
  key: {
    id,
    name,
    prefix: `${id.slice(0, 6)}…`,
    status: "active",
    owner: "alice",
    team: "team_red",
    team_name: "Red",
    user_id: "usr_alice",
    user_email: "alice@example.com",
    user_name: "Alice",
    budget_limit_krw: 0,
    allowed_models: [],
    denied_models: [],
    expires_at: "",
    created_at: "2026-11-01T00:00:00Z",
  },
  month_spend_krw: 1000,
  quotas: [],
  spend_ratio: null,
  rate_limit: rate(),
});

const own = (changes: Record<string, unknown> = {}) => ({
  daily: null,
  monthly: { limit_tokens: 0, limit_krw: 50_000, enabled: true },
  rate_override: { rpm: 30, tpm: null, note: "", updated_by: "admin", updated_at: "2026-12-01T00:00:00Z" },
  budget_limit_krw: null,
  ...changes,
});

const userDetail = (changes: Record<string, unknown> = {}) => ({
  scope: "user",
  id: "usr_alice",
  label: "alice@example.com",
  row: userRow(),
  own: own(),
  revision: "rev-1",
  defaults: { key_rpm: 60, key_tpm: 0 },
  keys: [{ id: "key_a1", name: "alice-main", team: "team_red", status: "active" }],
  ...changes,
});

const defaults = {
  rate: { key_rpm: 60, key_tpm: 0, key_rpm_source: "admin", key_tpm_source: "env" },
  own: { daily: null, monthly: null, rate_override: null, budget_limit_krw: null },
  quotas: [],
  revision: "drev",
  users_without_override: 41,
  overrides: { users: 3, keys: 2 },
  reload_interval_seconds: 30,
};

const page = (rows: unknown[]) => ({
  rows,
  total: rows.length,
  limit: 25,
  offset: 0,
  defaults: { key_rpm: 60, key_tpm: 0 },
});

function open(route = "/finops/limits", extra: Readonly<Record<string, ApiHandler>> = {}, readOnly = false) {
  const api = mockApi({
    "GET /admin/limits/users": () => page([userRow()]),
    "GET /admin/limits/keys": () => page([keyRow("key_a1", "alice-main"), keyRow("key_a2", "alice-ci")]),
    "GET /admin/limits/users/usr_alice": () => userDetail(),
    "GET /admin/limits/defaults": () => defaults,
    "GET /admin/teams": () => ({ teams: [], auth_teams: [{ id: "team_red", name: "Red" }] }),
    ...extra,
  });
  renderConsole(<LimitsAdminPage />, "finops.limits", { route, readOnly });
  return api;
}

beforeEach(() => {
  auth.role = "admin";
  auth.scopes = ["admin:read", "admin:write"];
});

describe("한도 관리 모델", () => {
  it("기본값 따름 / 제한 없음 / 값을 그대로 요청으로 옮기고 바뀐 부분만 보낸다", () => {
    const base = draftFromOwn(own());
    expect(base.rpm).toEqual({ mode: "value", value: "30" });
    expect(base.tpm).toEqual({ mode: "inherit", value: "" });
    const draft = { ...base, tpm: { mode: "unlimited" as const, value: "" }, monthlyKrw: "70,000" };
    const changed = changedSections(draft, base, "user");
    expect([...changed].sort()).toEqual(["monthly", "tpm"]);
    expect(bodyForSections(draft, "user", changed)).toEqual({
      monthly: { limit_tokens: 0, limit_krw: 70_000 },
      tpm: { mode: "unlimited" },
      note: "",
    });
    expect(bodyForSections({ ...base, monthlyKrw: "" }, "user", new Set(["monthly"]))).toEqual({
      monthly: null,
    });
    expect(
      bodyForSections({ ...base, rpm: { mode: "inherit", value: "" } }, "user", new Set(["rpm"])),
    ).toMatchObject({
      rpm: { mode: "inherit" },
    });
  });

  it("잘못된 값을 필드별로 알려 준다", () => {
    const base = draftFromOwn(own());
    const errors = validateDraft(
      { ...base, monthlyKrw: "abc", dailyTokens: "1.5", rpm: { mode: "value", value: "" }, budget: "1.234" },
      "api_key",
    );
    expect(errors.monthlyKrw).toMatch(/숫자/u);
    expect(errors.dailyTokens).toMatch(/정수/u);
    expect(errors.rpm).toMatch(/1 이상/u);
    expect(errors.budget).toMatch(/소수점 둘째/u);
    expect(validateDraft(base, "user")).toEqual({});
  });
});

describe("한도 관리 화면", () => {
  it("사용자마다 지출 계량기, 속도 제한 출처, 현재 분당 사용량과 429 수를 보여 준다", async () => {
    open();
    const table = within(await screen.findByRole("table", { name: "사용자별 한도" }));
    const row = within(table.getByText("alice@example.com").closest("tr") as HTMLElement);
    expect(row.getByRole("meter", { name: "사용자 월간 한도" })).toHaveAttribute("aria-valuenow", "84");
    expect(row.getByText(/₩42,000 \/ ₩50,000/u)).toBeInTheDocument();
    expect(row.getByText("사용자")).toBeInTheDocument();
    expect(row.getByText("RPM 30")).toBeInTheDocument();
    expect(row.getByText("4건")).toBeInTheDocument();
    expect(screen.getByText(/기본 속도 제한: 키마다 RPM 60/u)).toBeInTheDocument();
  });

  it("상세에서 월간 금액과 RPM을 바꾸면 수정 번호와 함께 바뀐 항목만 저장한다", async () => {
    const api = open("/finops/limits?item=usr_alice", {
      "PUT /admin/limits/users/usr_alice": (options) =>
        userDetail({
          revision: "rev-2",
          own: own({ monthly: { limit_tokens: 0, limit_krw: 80_000, enabled: true } }),
          ...(options.body ? {} : {}),
        }),
    });
    const sheet = within(await screen.findByRole("dialog", { name: /사용자 한도 · alice@example.com/u }));
    const monthly = await sheet.findByRole("group", { name: "월간 한도" });
    const krw = within(monthly).getByRole("textbox", { name: "금액 (원)" });
    await userEvent.clear(krw);
    await userEvent.type(krw, "80000");
    const rpm = sheet.getByRole("textbox", { name: "RPM 값" });
    await userEvent.clear(rpm);
    await userEvent.type(rpm, "120");
    await userEvent.click(sheet.getByRole("button", { name: "저장" }));
    await waitFor(() => expect(api.bodies("PUT /admin/limits/users/usr_alice")).toHaveLength(1));
    expect(api.bodies("PUT /admin/limits/users/usr_alice")[0]).toEqual({
      revision: "rev-1",
      monthly: { limit_tokens: 0, limit_krw: 80_000 },
      rpm: { mode: "value", value: 120 },
      note: "",
    });
    await waitFor(() => expect(toast.success).toHaveBeenCalled());
    expect(String(toast.success.mock.calls[0]?.[0])).toContain("한도를 저장했습니다.");
  });

  it("잘못된 값은 저장하지 않고 필드에 오류를 보여 준다", async () => {
    const api = open("/finops/limits?item=usr_alice");
    const sheet = within(await screen.findByRole("dialog", { name: /사용자 한도/u }));
    const daily = within(await sheet.findByRole("group", { name: "일간 한도" }));
    await userEvent.type(daily.getByRole("textbox", { name: "토큰" }), "12.5");
    await userEvent.click(sheet.getByRole("button", { name: "저장" }));
    expect(await sheet.findByText("일간 토큰은(는) 정수여야 합니다.")).toBeInTheDocument();
    expect(sheet.getByRole("button", { name: "저장" })).toBeDisabled();
    expect(api.bodies("PUT /admin/limits/users/usr_alice")).toHaveLength(0);
  });

  it("TPM을 제한 없음으로, RPM을 기본값 따름으로 바꿀 수 있다", async () => {
    const api = open("/finops/limits?item=usr_alice", {
      "PUT /admin/limits/users/usr_alice": () =>
        userDetail({ revision: "rev-2", own: own({ rate_override: null }) }),
    });
    const sheet = within(await screen.findByRole("dialog", { name: /사용자 한도/u }));
    await userEvent.click(
      within(await sheet.findByRole("group", { name: "TPM 설정 방식" })).getByRole("button", {
        name: "제한 없음",
      }),
    );
    await userEvent.click(
      within(sheet.getByRole("group", { name: "RPM 설정 방식" })).getByRole("button", {
        name: /기본값 따름 \(60\)/u,
      }),
    );
    await userEvent.click(sheet.getByRole("button", { name: "저장" }));
    await waitFor(() => expect(api.bodies("PUT /admin/limits/users/usr_alice")).toHaveLength(1));
    expect(api.bodies("PUT /admin/limits/users/usr_alice")[0]).toMatchObject({
      rpm: { mode: "inherit" },
      tpm: { mode: "unlimited" },
    });
  });

  it("다른 관리자가 먼저 바꿨으면 충돌을 알리고 최신 값을 다시 불러온다", async () => {
    let detailCalls = 0;
    open("/finops/limits?item=usr_alice", {
      "GET /admin/limits/users/usr_alice": () => {
        detailCalls += 1;
        return detailCalls === 1
          ? userDetail()
          : userDetail({
              revision: "rev-9",
              own: own({ monthly: { limit_tokens: 0, limit_krw: 99_000, enabled: true } }),
            });
      },
      "PUT /admin/limits/users/usr_alice": () => {
        throw new AppError("changed", {
          kind: "http",
          status: 409,
          code: "limit_conflict",
          requestId: "req_c",
        });
      },
    });
    const sheet = within(await screen.findByRole("dialog", { name: /사용자 한도/u }));
    const krw = within(await sheet.findByRole("group", { name: "월간 한도" })).getByRole("textbox", {
      name: "금액 (원)",
    });
    await userEvent.clear(krw);
    await userEvent.type(krw, "1");
    await userEvent.click(sheet.getByRole("button", { name: "저장" }));
    expect(await sheet.findByText(/다른 관리자가 먼저 이 한도를 바꿨습니다/u)).toBeInTheDocument();
    await userEvent.click(sheet.getByRole("button", { name: "최신 값 불러오기" }));
    await waitFor(() => expect(krw).toHaveValue("99000"));
    expect(sheet.queryByText(/다른 관리자가 먼저/u)).not.toBeInTheDocument();
  });

  it("키 두 개를 골라 미리보기로 전후를 확인한 뒤 일괄 적용한다", async () => {
    const result = (dryRun: boolean) => ({
      dry_run: dryRun,
      scope: "api_key",
      affected: 2,
      changed: 2,
      targets: ["key_a1", "key_a2"].map((id) => ({
        id,
        label: id === "key_a1" ? "alice-main" : "alice-ci",
        changed: true,
        before: { daily: null, monthly: null, rate_override: null, budget_limit_krw: 0 },
        after: {
          daily: null,
          monthly: { limit_tokens: 0, limit_krw: 1000, enabled: true },
          rate_override: null,
          budget_limit_krw: 0,
        },
      })),
    });
    const api = open("/finops/limits?tab=keys", {
      "POST /admin/limits/bulk": (options) => result((options.body as { dry_run: boolean }).dry_run),
    });
    const table = within(await screen.findByRole("table", { name: "키별 한도" }));
    await userEvent.click(table.getByRole("checkbox", { name: "alice-main 선택" }));
    await userEvent.click(table.getByRole("checkbox", { name: "alice-ci 선택" }));
    await userEvent.click(screen.getByRole("button", { name: "일괄 변경" }));
    const dialog = within(await screen.findByRole("dialog", { name: /2개 키 한도 일괄 변경/u }));
    expect(dialog.getByRole("button", { name: "적용" })).toBeDisabled();
    await userEvent.click(dialog.getByRole("checkbox", { name: "월간 한도 바꾸기" }));
    await userEvent.type(
      within(dialog.getByRole("group", { name: "월간 한도" })).getByRole("textbox", { name: "금액 (원)" }),
      "1000",
    );
    await userEvent.click(dialog.getByRole("button", { name: "미리보기" }));
    const preview = within(await dialog.findByRole("table", { name: "대상별 변경 전후" }));
    expect(preview.getAllByText("₩1,000")).toHaveLength(2);
    expect(preview.getAllByText("없음")).toHaveLength(2);
    await userEvent.click(dialog.getByRole("button", { name: "2개에 적용" }));
    await waitFor(() => expect(api.bodies("POST /admin/limits/bulk")).toHaveLength(2));
    const [first, second] = api.bodies("POST /admin/limits/bulk") as Array<Record<string, unknown>>;
    expect(first).toEqual({
      scope: "api_key",
      ids: ["key_a1", "key_a2"],
      change: { monthly: { limit_tokens: 0, limit_krw: 1000 } },
      dry_run: true,
    });
    expect(second).toEqual({ ...first, dry_run: false });
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
  });

  it("미리보기 뒤에 값을 바꾸면 다시 미리보기 전까지 적용할 수 없다", async () => {
    open("/finops/limits?tab=keys", {
      "POST /admin/limits/bulk": () => ({
        dry_run: true,
        scope: "api_key",
        affected: 1,
        changed: 1,
        targets: [],
      }),
    });
    const table = within(await screen.findByRole("table", { name: "키별 한도" }));
    await userEvent.click(table.getByRole("checkbox", { name: "alice-main 선택" }));
    await userEvent.click(screen.getByRole("button", { name: "일괄 변경" }));
    const dialog = within(await screen.findByRole("dialog", { name: /1개 키/u }));
    await userEvent.click(dialog.getByRole("checkbox", { name: "RPM 바꾸기" }));
    await userEvent.click(
      within(dialog.getByRole("group", { name: "RPM 설정 방식" })).getByRole("button", { name: "제한 없음" }),
    );
    await userEvent.click(dialog.getByRole("button", { name: "미리보기" }));
    expect(await dialog.findByRole("button", { name: "1개에 적용" })).toBeEnabled();
    await userEvent.click(
      within(dialog.getByRole("group", { name: "RPM 설정 방식" })).getByRole("button", { name: "값" }),
    );
    expect(dialog.getByText(/다시 미리보기 하세요/u)).toBeInTheDocument();
    expect(dialog.getByRole("button", { name: "적용" })).toBeDisabled();
  });

  it("읽기 전용 관리자는 모든 변경이 꺼지고 이유를 본다", async () => {
    auth.scopes = ["admin:read"];
    open("/finops/limits?item=usr_alice");
    expect(
      await screen.findByText(/한도를 변경하려면 admin:write 권한이 필요합니다. 지금은 읽기만/u),
    ).toBeInTheDocument();
    const sheet = within(await screen.findByRole("dialog", { name: /사용자 한도/u }));
    expect(
      within(await sheet.findByRole("group", { name: "월간 한도" })).getByRole("textbox", {
        name: "금액 (원)",
      }),
    ).toBeDisabled();
    expect(sheet.getByRole("button", { name: "저장" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "일괄 변경" })).toBeDisabled();
  });

  it("기본값 탭은 상속 순서와 기본값을 따르는 사용자 수를 알려 준다", async () => {
    const api = open("/finops/limits?tab=defaults", {
      "PUT /admin/limits/defaults": () => ({
        ...defaults,
        revision: "drev2",
        rate: { ...defaults.rate, key_rpm: 90 },
      }),
    });
    expect(await screen.findByText(/지금 사용자 41명이 자기 속도 제한 설정 없이/u)).toBeInTheDocument();
    const rpm = screen.getByRole("textbox", { name: "키마다 RPM" });
    await userEvent.clear(rpm);
    await userEvent.type(rpm, "90");
    await userEvent.click(screen.getByRole("button", { name: "기본값 저장" }));
    await waitFor(() =>
      expect(api.bodies("PUT /admin/limits/defaults")).toEqual([{ revision: "drev", key_rpm: 90 }]),
    );
  });

  it("팀 관리자는 낮추기만 할 수 있다는 안내를 보고, 제한 없음을 고를 수 없고, 거절 이유를 폼에서 본다", async () => {
    auth.role = "team_admin";
    auth.scopes = ["admin:read"];
    const message = "팀 관리자는 한도를 낮추기만 할 수 있습니다. 늘리거나 없앨 수 없는 항목: 월 금액 한도";
    open("/finops/limits?item=usr_alice", {
      "PUT /admin/limits/users/usr_alice": () => {
        throw new AppError(message, {
          kind: "http",
          status: 403,
          code: "limit_loosen_forbidden",
          requestId: "req_loosen",
        });
      },
    });
    const sheet = within(await screen.findByRole("dialog", { name: /사용자 한도/u }));
    expect(
      await sheet.findByText(/팀 관리자는 한도를 낮추기만 할 수 있습니다\. 제한 없음으로/u),
    ).toBeInTheDocument();
    for (const dimension of ["RPM", "TPM"]) {
      const modes = within(sheet.getByRole("group", { name: `${dimension} 설정 방식` }));
      expect(modes.queryByRole("button", { name: "제한 없음" })).not.toBeInTheDocument();
      expect(modes.getByRole("button", { name: "값" })).toBeInTheDocument();
    }
    const krw = within(sheet.getByRole("group", { name: "월간 한도" })).getByRole("textbox", {
      name: "금액 (원)",
    });
    await userEvent.clear(krw);
    await userEvent.type(krw, "90000");
    await userEvent.click(sheet.getByRole("button", { name: "저장" }));
    expect(await sheet.findByText(message)).toBeInTheDocument();
    await userEvent.type(krw, "0");
    expect(sheet.queryByText(message)).not.toBeInTheDocument();
  });

  it("팀 관리자의 일괄 미리보기는 바꿀 수 없는 대상과 이유를 보여 주고 적용을 막는다", async () => {
    auth.role = "team_admin";
    auth.scopes = ["admin:read"];
    const refusal =
      "팀 관리자는 한도를 낮추기만 할 수 있습니다. 늘리거나 없앨 수 없는 항목: 요청당 예산 한도";
    open("/finops/limits?tab=keys", {
      "POST /admin/limits/bulk": () => ({
        dry_run: true,
        scope: "api_key",
        affected: 2,
        changed: 1,
        refused: 1,
        targets: ["key_a1", "key_a2"].map((id) => ({
          id,
          label: id === "key_a1" ? "alice-main" : "alice-ci",
          changed: id === "key_a2",
          before: {
            daily: null,
            monthly: null,
            rate_override: null,
            budget_limit_krw: id === "key_a1" ? 20 : 30,
          },
          after: {
            daily: null,
            monthly: null,
            rate_override: null,
            budget_limit_krw: id === "key_a1" ? 20 : 25,
          },
          refusal:
            id === "key_a1"
              ? { code: "limit_loosen_forbidden", field: "budget_limit_krw", message: refusal }
              : null,
        })),
      }),
    });
    const table = within(await screen.findByRole("table", { name: "키별 한도" }));
    await userEvent.click(table.getByRole("checkbox", { name: "alice-main 선택" }));
    await userEvent.click(table.getByRole("checkbox", { name: "alice-ci 선택" }));
    await userEvent.click(screen.getByRole("button", { name: "일괄 변경" }));
    const dialog = within(await screen.findByRole("dialog", { name: /2개 키 한도 일괄 변경/u }));
    expect(dialog.getByText(/팀 관리자는 한도를 낮추기만 할 수 있습니다\. 미리보기가/u)).toBeInTheDocument();
    await userEvent.click(dialog.getByRole("checkbox", { name: "요청당 상한 바꾸기" }));
    await userEvent.type(dialog.getByRole("textbox", { name: "요청 1건의 예상 비용 상한 (원)" }), "25");
    await userEvent.click(dialog.getByRole("button", { name: "미리보기" }));
    const preview = within(await dialog.findByRole("table", { name: "대상별 변경 전후" }));
    const row = within(preview.getByText("alice-main").closest("tr") as HTMLElement);
    expect(row.getByText("바꿀 수 없음")).toBeInTheDocument();
    expect(row.getByText(refusal)).toBeInTheDocument();
    expect(dialog.getByText(/1개 대상은 한도를 낮추는 변경이 아니어서/u)).toBeInTheDocument();
    expect(dialog.getByRole("button", { name: "1개에 적용" })).toBeDisabled();
  });

  it("목록을 불러오지 못하면 요청 ID와 다시 시도를 보여 준다", async () => {
    open("/finops/limits", {
      "GET /admin/limits/users": () => {
        throw apiFailure("boom", 500, "req_limits");
      },
    });
    expect(await screen.findByText(/req_limits/u)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "다시 시도" })).toBeInTheDocument();
  });
});
