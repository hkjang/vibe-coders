import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { renderConsole } from "@/features/console/docs/console-test-support";
import { mockApi, type ApiHandler } from "@/test/api";

import { LimitsAdminPage } from "./LimitsAdminPage";

const auth = vi.hoisted(() => ({ role: "admin", scopes: ["admin:read", "admin:write"] }));
vi.mock("@/app/auth/AuthProvider", async () => {
  const { testAuth } = await import("@/test/auth");
  return { useAuth: () => testAuth({ role: auth.role, scopes: auth.scopes }) };
});
const toast = vi.hoisted(() => ({ success: vi.fn(), error: vi.fn(), info: vi.fn(), warning: vi.fn() }));
vi.mock("@/shared/notifications/toast", () => ({ toast }));

const liveKey = (changes: Record<string, unknown> = {}) => ({
  id: "key_a1",
  name: "alice-main",
  status: "active",
  revision: "a".repeat(64),
  registered: true,
  rpm: 12,
  tpm: 48_000,
  requests: 12,
  tokens: 48_000,
  errors: 0,
  throttled: 1,
  last_seen_at: "2026-12-15T03:00:10Z",
  limit_rpm: 30,
  limit_tpm: 0,
  ...changes,
});

const liveAnswer = (changes: Record<string, unknown> = {}) => ({
  generated_at: "2026-12-15T03:00:15Z",
  window_seconds: 60,
  bucket_seconds: 10,
  until: "2026-12-15T03:00:10Z",
  latest_at: "2026-12-15T03:00:10Z",
  instances: 2,
  sort: "tokens",
  totals: {
    rpm: 15,
    tpm: 60_000,
    requests: 15,
    tokens: 60_000,
    errors: 2,
    throttled: 1,
    active_groups: 2,
    active_keys: 3,
  },
  groups: [
    {
      id: "user:usr_alice",
      user_id: "usr_alice",
      label: "A***e (al***@example.com)",
      team: "team_red",
      rpm: 13,
      tpm: 50_000,
      requests: 13,
      tokens: 50_000,
      errors: 0,
      throttled: 1,
      token_share: 0.833,
      limit_user_rpm: 0,
      limit_user_tpm: 0,
      keys: [
        liveKey(),
        liveKey({ id: "key_a2", name: "alice-ci", status: "disabled", revision: "b".repeat(64) }),
      ],
    },
    {
      id: "key:anonymous",
      user_id: "",
      label: "",
      team: "",
      rpm: 2,
      tpm: 10_000,
      requests: 2,
      tokens: 10_000,
      errors: 2,
      throttled: 0,
      token_share: 0.167,
      limit_user_rpm: 0,
      limit_user_tpm: 0,
      keys: [
        liveKey({ id: "anonymous", name: "", status: "", revision: "", registered: false, limit_rpm: 0 }),
      ],
    },
  ],
  collector: {
    enabled: true,
    instance: "gw-1/abc123",
    dropped_events: 0,
    dropped_rows: 0,
    failed_rows: 0,
    last_flush_at: "2026-12-15T03:00:11Z",
  },
  ...changes,
});

function open(extra: Readonly<Record<string, ApiHandler>> = {}) {
  const api = mockApi({
    "GET /admin/limits/live": () => liveAnswer(),
    ...extra,
  });
  renderConsole(<LimitsAdminPage />, "finops.limits", { route: "/finops/limits?tab=live" });
  return api;
}

beforeEach(() => {
  auth.role = "admin";
  auth.scopes = ["admin:read", "admin:write"];
  toast.success.mockReset();
});

describe("실시간 사용량", () => {
  it("전체 RPM·TPM과 사용자 순위, 사용자별 키를 마스킹된 이름으로 보여 준다", async () => {
    const api = open();
    const table = within(await screen.findByRole("table", { name: "실시간 사용량 순위" }));
    const stats = within(screen.getByRole("region", { name: "전체 실시간 사용량" }));
    expect(stats.getByText("60,000")).toBeInTheDocument();
    expect(screen.getByText(/게이트웨이 2대 합산/u)).toBeInTheDocument();
    const alice = within(table.getByText("A***e (al***@example.com)").closest("tr") as HTMLElement);
    expect(alice.getByText("83.3%")).toBeInTheDocument();
    expect(alice.getByText("일시정지됨")).toBeInTheDocument();
    expect(alice.getAllByText(/RPM 12(\.0)? \/ 30 · TPM 48,000/u)).toHaveLength(2);
    expect(alice.getByRole("button", { name: "alice-main 일시정지" })).toBeEnabled();
    expect(alice.getByRole("button", { name: "alice-ci 다시 사용" })).toBeEnabled();
    // An identity the gateway does not manage as a key cannot be suspended.
    const anon = within(table.getByText("anonymous", { selector: "strong" }).closest("tr") as HTMLElement);
    expect(anon.getByText("관리 키 아님")).toBeInTheDocument();
    expect(anon.queryByRole("button")).toBeNull();
    expect(api.calls.find((call) => call.key === "GET /admin/limits/live")?.options.query).toEqual({
      window: 60,
      sort: "tokens",
      limit: 50,
    });
  });

  it("기간과 정렬을 바꾸면 그 조건으로 다시 불러온다", async () => {
    const api = open();
    await screen.findByRole("table", { name: "실시간 사용량 순위" });
    await userEvent.selectOptions(screen.getByRole("combobox", { name: "기간" }), "300");
    await userEvent.selectOptions(screen.getByRole("combobox", { name: "정렬" }), "throttled");
    await waitFor(() =>
      expect(api.calls.at(-1)?.options.query).toEqual({ window: 300, sort: "throttled", limit: 50 }),
    );
  });

  it("사유를 적고 확인하면 실시간 답이 준 수정 번호로 키를 일시정지한다", async () => {
    const api = open({ "PATCH /admin/api-keys/key_a1": () => ({ id: "key_a1", status: "disabled" }) });
    const table = within(await screen.findByRole("table", { name: "실시간 사용량 순위" }));
    await userEvent.click(table.getByRole("button", { name: "alice-main 일시정지" }));
    const dialog = within(await screen.findByRole("dialog", { name: "키 일시정지" }));
    expect(dialog.getByText(/다음 요청부터 거절/u)).toBeInTheDocument();
    await userEvent.type(dialog.getByRole("textbox", { name: /변경 사유/u }), "TPM 과다 사용");
    await userEvent.click(dialog.getByRole("button", { name: "일시정지" }));
    await waitFor(() => expect(api.bodies("PATCH /admin/api-keys/key_a1")).toHaveLength(1));
    expect(api.bodies("PATCH /admin/api-keys/key_a1")[0]).toEqual({
      status: "disabled",
      review: { reason: "TPM 과다 사용", expected_revision: "a".repeat(64) },
    });
    await waitFor(() => expect(toast.success).toHaveBeenCalledWith("키를 일시정지했습니다."));
  });

  it("쓰기 권한이 없으면 일시정지 버튼을 끄고 이유를 알려 준다", async () => {
    auth.role = "auditor";
    auth.scopes = ["admin:read"];
    open();
    const table = within(await screen.findByRole("table", { name: "실시간 사용량 순위" }));
    const button = table.getByRole("button", { name: "alice-main 일시정지" });
    expect(button).toBeDisabled();
    expect(button).toHaveAttribute("title", expect.stringContaining("admin:write"));
  });

  it("집계하지 못한 사용량이 있으면 요청 처리와 무관하다는 안내와 함께 알린다", async () => {
    open({
      "GET /admin/limits/live": () =>
        liveAnswer({
          collector: {
            enabled: true,
            instance: "gw-1",
            dropped_events: 3,
            dropped_rows: 0,
            failed_rows: 2,
            last_flush_at: "",
          },
        }),
    });
    expect(await screen.findByText(/대기열 초과 3건, 저장 실패 2건/u)).toBeInTheDocument();
    expect(screen.getByText(/요청 처리에는 영향이 없으며/u)).toBeInTheDocument();
  });

  it("끝난 요청이 없으면 빈 상태를 보여 준다", async () => {
    open({
      "GET /admin/limits/live": () =>
        liveAnswer({
          groups: [],
          totals: {
            rpm: 0,
            tpm: 0,
            requests: 0,
            tokens: 0,
            errors: 0,
            throttled: 0,
            active_groups: 0,
            active_keys: 0,
          },
        }),
    });
    expect(await screen.findByText("최근 1분 동안 끝난 요청이 없습니다.")).toBeInTheDocument();
  });
});
