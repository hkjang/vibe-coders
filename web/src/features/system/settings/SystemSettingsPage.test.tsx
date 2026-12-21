import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import axe from "axe-core";
import { toast } from "sonner";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { SystemSettingsPage } from "@/features/system/settings/SystemSettingsPage";
import { AppError } from "@/shared/api/error";
import { apiFailure, mockApi as createMockApi } from "@/test/api";
import { renderScreen } from "@/test/render";
import { FeatureAccessHarness } from "@/test/feature-access";

const mockApi = (handlers: Parameters<typeof createMockApi>[0]) =>
  createMockApi({
    "GET /admin/ui-telemetry/summary": () => ({
      enabled: false,
      days: 7,
      from: "2026-09-22T00:00:00Z",
      to: "2026-09-29T00:00:00Z",
      retention_days: 30,
      visit_limit: 100_000,
      features: [],
    }),
    ...handlers,
  });

const authState = vi.hoisted(() => ({ scopes: ["admin:read", "admin:write"] as readonly string[] }));

vi.mock("@/app/auth/AuthProvider", async () => {
  const { testAuth } = await import("@/test/auth");
  return { useAuth: () => testAuth({ scopes: authState.scopes }) };
});

const clickhouseUrl = {
  key: "clickhouse.url",
  category: "clickhouse",
  type: "string",
  description: "ClickHouse HTTP 주소",
  is_secret: false,
  is_set: true,
  read_only: false,
  restart_required: true,
  source: "admin",
  effective_source: "db_setting",
  value: "http://clickhouse:8123",
  permission_group: "ops",
  can_write: true,
  version: 3,
  updated_at: "2026-09-01T00:00:00Z",
  updated_by: "operator@example.com",
};

const clickhousePassword = {
  key: "clickhouse.password",
  category: "clickhouse",
  type: "string",
  description: "ClickHouse 접속 비밀번호",
  is_secret: true,
  is_set: true,
  read_only: false,
  restart_required: false,
  source: "admin",
  effective_source: "db_setting",
  value: "********",
  permission_group: "security",
  can_write: true,
};

const rawBodies = {
  key: "logging.raw_bodies",
  category: "logging",
  type: "bool",
  description: "요청·응답 원문 저장",
  is_secret: false,
  is_set: true,
  read_only: true,
  restart_required: false,
  source: "env",
  effective_source: "bootstrap_env",
  value: "false",
  permission_group: "security",
  can_write: false,
};

function consoleFeatureSetting(field: string, value: string, type = "string") {
  return {
    key: `ui.app.feature.system.settings.${field}`,
    category: "ui.app.features",
    type,
    description: `시스템 설정의 ${field}`,
    is_secret: false,
    is_set: true,
    read_only: false,
    restart_required: false,
    source: "env",
    effective_source: "bootstrap_env",
    value,
    permission_group: "admin",
    can_write: true,
  };
}

const effectiveSettings = {
  settings: [
    clickhouseUrl,
    clickhousePassword,
    rawBodies,
    {
      key: "ui.app.enabled",
      category: "ui.app",
      type: "bool",
      description: "신규 콘솔 활성화",
      is_secret: false,
      is_set: true,
      read_only: false,
      restart_required: false,
      source: "admin",
      effective_source: "db_setting",
      value: "true",
      permission_group: "admin",
      can_write: true,
      version: 1,
    },
    consoleFeatureSetting("status", "legacy"),
    consoleFeatureSetting("roles", "super_admin,admin", "csv"),
    consoleFeatureSetting("rollout", "0", "int"),
    consoleFeatureSetting("readonly", "true", "bool"),
  ],
  category: "",
  resolution_order: ["request_override", "runtime_flag", "db_setting", "bootstrap_env"],
  this_pod: {
    hostname: "gateway-0",
    last_reload_at: "2026-09-06T00:00:00Z",
    up_to_date: true,
    reload_interval: "30s",
  },
};

function renderPage(route = "/system/settings") {
  return renderScreen(
    <FeatureAccessHarness featureId="system.settings">
      <SystemSettingsPage />
    </FeatureAccessHarness>,
    { route, path: "/system/settings" },
  );
}

afterEach(() => {
  vi.restoreAllMocks();
  authState.scopes = ["admin:read", "admin:write"];
});

describe("SystemSettingsPage — 런타임 설정", () => {
  beforeEach(() => {
    authState.scopes = ["admin:read", "admin:write"];
  });

  it("renders runtime settings, masks secrets and reports pod convergence", async () => {
    mockApi({ "GET /admin/settings/effective": () => effectiveSettings });
    renderPage();

    expect(await screen.findByText("clickhouse.url")).toBeVisible();
    expect(screen.getByText("http://clickhouse:8123")).toBeVisible();
    expect(screen.getByText("설정됨 (표시하지 않음)")).toBeVisible();
    expect(screen.queryByText("********")).not.toBeInTheDocument();
    expect(screen.getByText(/gateway-0/)).toBeVisible();
    // Console rollout keys belong to their own tab.
    expect(screen.queryByText("ui.app.enabled")).not.toBeInTheDocument();
    expect(screen.getByRole("link", { name: /기존 화면에서 열기/ })).toHaveAttribute(
      "href",
      "/admin#/settings",
    );
  });

  it("shows an empty state when the filter matches nothing", async () => {
    mockApi({ "GET /admin/settings/effective": () => ({ ...effectiveSettings, settings: [] }) });
    renderPage();

    expect(await screen.findByText("조건에 맞는 설정이 없습니다.")).toBeVisible();
  });

  it("keeps the request ID visible when the settings query fails", async () => {
    mockApi({
      "GET /admin/settings/effective": () => {
        throw apiFailure("설정을 불러오지 못했습니다.", 503, "req-settings-1");
      },
    });
    renderPage();

    expect(await screen.findByText("요청 ID: req-settings-1")).toBeVisible();
  });

  it("disables writes and explains the missing scope for a read-only operator", async () => {
    authState.scopes = ["admin:read"];
    mockApi({ "GET /admin/settings/effective": () => effectiveSettings });
    renderPage();

    expect(await screen.findByText("변경 권한이 없습니다.")).toBeVisible();
    expect(screen.getByRole("button", { name: "ClickHouse 연결 테스트" })).toBeDisabled();
    expect(screen.getByText("연결 테스트에는 admin:write 권한이 필요합니다.")).toBeVisible();
  });

  it("saves a setting value with the change reason and the expected version", async () => {
    const api = mockApi({
      "GET /admin/settings/effective": () => effectiveSettings,
      "GET /admin/settings/history": () => ({ history: [] }),
      "PUT /admin/settings/by-key/clickhouse.url": () => clickhouseUrl,
    });
    const user = userEvent.setup();
    renderPage();

    await user.click(await screen.findByRole("button", { name: "clickhouse.url 설정 열기" }));
    const valueInput = await screen.findByLabelText("새 값");
    await user.clear(valueInput);
    await user.type(valueInput, "http://clickhouse:9000");
    await user.type(screen.getByLabelText("변경 사유"), "노드 교체");
    await user.click(screen.getByRole("button", { name: "저장" }));

    await waitFor(() =>
      expect(api.bodies("PUT /admin/settings/by-key/clickhouse.url")).toEqual([
        { value: "http://clickhouse:9000", reason: "노드 교체", expected_version: 3 },
      ]),
    );
  });

  it("offers no rollback for a secret and never seeds its editor with a value", async () => {
    mockApi({
      "GET /admin/settings/effective": () => effectiveSettings,
      "GET /admin/settings/history": () => ({ history: [] }),
    });
    const user = userEvent.setup();
    renderPage();

    await user.click(await screen.findByRole("button", { name: "clickhouse.password 설정 열기" }));
    expect(await screen.findByLabelText("새 비밀값")).toHaveValue("");
    expect(screen.getByRole("button", { name: "이전 값으로 롤백" })).toBeDisabled();
  });

  it("restores the category filter from the URL", async () => {
    mockApi({ "GET /admin/settings/effective": () => effectiveSettings });
    renderPage("/system/settings?category=logging");

    expect(await screen.findByText("logging.raw_bodies")).toBeVisible();
    expect(screen.queryByText("clickhouse.url")).not.toBeInTheDocument();
  });

  it("has no automated accessibility violations", async () => {
    mockApi({ "GET /admin/settings/effective": () => effectiveSettings });
    const { container } = renderPage();

    await screen.findByText("clickhouse.url");
    expect((await axe.run(container)).violations).toEqual([]);
  });
});

describe("SystemSettingsPage — 콘솔 전환", () => {
  it("shows Korean-first rollout values and explains that an empty role list keeps the feature defaults", async () => {
    mockApi({ "GET /admin/settings/effective": () => effectiveSettings });
    const user = userEvent.setup();
    renderPage("/system/settings?tab=console");

    const rolloutHeading = await screen.findByRole("heading", { name: "기능별 전환 상태" });
    const rolloutSection = rolloutHeading.closest("section");
    expect(rolloutSection).not.toBeNull();
    const rollout = within(screen.getByRole("table", { name: "기능별 콘솔 전환 상태" }));
    expect(await rollout.findByText("기존 화면")).toBeVisible();
    expect(rollout.getByText("legacy")).toBeVisible();
    expect(rollout.getByText("최고 관리자, 관리자")).toBeVisible();
    expect(rollout.getByText("super_admin, admin")).toBeVisible();
    expect(rollout.getByText("0%")).toBeVisible();
    expect(rollout.getByText("쓰기 차단")).toBeVisible();
    expect(rollout.getByText("true")).toBeVisible();

    await user.click(rollout.getByRole("button", { name: "시스템 설정 전환 설정 편집" }));
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByLabelText("전환 상태")).toHaveDisplayValue("기존 화면 (legacy)");
    for (const statusLabel of [
      "숨김 (hidden)",
      "기존 화면 (legacy)",
      "읽기 전용 미리보기 (preview_read_only)",
      "미리보기 (preview)",
      "정식 (stable)",
      "지원 종료 예정 (deprecated)",
      "종료 (retired)",
    ]) {
      expect(within(dialog).getByRole("option", { name: statusLabel })).toBeInTheDocument();
    }
    expect(within(dialog).getByLabelText("읽기 전용 강제")).toHaveDisplayValue("쓰기 차단 (true)");
    expect(within(dialog).getByText("현재 대상: 최고 관리자, 관리자")).toBeVisible();
    expect(within(dialog).getByText("역할 코드: super_admin, admin")).toBeVisible();
    expect(
      within(dialog).getByText(
        "역할 코드를 쉼표로 구분합니다. 비우면 기능 전환 목록에 정의된 이 기능의 기본 역할 제한을 유지합니다.",
      ),
    ).toBeVisible();

    const roles = within(dialog).getByLabelText("미리보기 대상 역할");
    await user.clear(roles);
    expect(within(dialog).getByText("현재 대상: 기능별 기본 역할 제한")).toBeVisible();
  });

  it("saves all changed rollout fields atomically with the reason and zero versions for absent overrides", async () => {
    const api = mockApi({
      "GET /admin/settings/effective": () => effectiveSettings,
      "PUT /admin/settings/bulk": () => ({ ok: true, applied: 4 }),
    });
    const user = userEvent.setup();
    renderPage("/system/settings?tab=console");

    expect(await screen.findByText("ui.app.enabled")).toBeVisible();
    expect(screen.getAllByText("변경 후 새로고침이 필요합니다.").length).toBeGreaterThan(0);

    await user.click(screen.getByRole("button", { name: "시스템 설정 전환 설정 편집" }));
    const dialog = await screen.findByRole("dialog");
    await user.selectOptions(within(dialog).getByLabelText("전환 상태"), "preview");
    const roles = within(dialog).getByLabelText("미리보기 대상 역할");
    await user.clear(roles);
    await user.type(roles, "viewer,developer");
    const rollout = within(dialog).getByLabelText("점진 배포 비율(%)");
    await user.clear(rollout);
    await user.type(rollout, "35");
    await user.selectOptions(within(dialog).getByLabelText("읽기 전용 강제"), "false");
    await user.type(within(dialog).getByLabelText("변경 사유"), "  점진 배포 확대  ");
    expect(within(dialog).getByText("현재 대상: 조회자, 개발자")).toBeVisible();
    await user.click(within(dialog).getByRole("button", { name: "저장" }));

    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(api.bodies("PUT /admin/settings/bulk")).toEqual([
      {
        settings: [
          { key: "ui.app.feature.system.settings.status", value: "preview", expected_version: 0 },
          { key: "ui.app.feature.system.settings.roles", value: "viewer,developer", expected_version: 0 },
          { key: "ui.app.feature.system.settings.rollout", value: "35", expected_version: 0 },
          { key: "ui.app.feature.system.settings.readonly", value: "false", expected_version: 0 },
        ],
        reason: "점진 배포 확대",
      },
    ]);
    expect(api.calls.filter((call) => call.key.startsWith("PUT ")).map((call) => call.key)).toEqual([
      "PUT /admin/settings/bulk",
    ]);
    expect(api.calls.filter((call) => call.key === "GET /admin/settings/effective")).toHaveLength(2);
  });

  it("sends only changed fields with the existing override version, including an intentionally empty role list", async () => {
    const api = mockApi({
      "GET /admin/settings/effective": () => ({
        ...effectiveSettings,
        settings: effectiveSettings.settings.map((setting) =>
          setting.key === "ui.app.feature.system.settings.roles"
            ? { ...setting, version: 7, source: "admin" }
            : setting,
        ),
      }),
      "PUT /admin/settings/bulk": () => ({ ok: true, applied: 1 }),
    });
    const user = userEvent.setup();
    renderPage("/system/settings?tab=console");
    await user.click(await screen.findByRole("button", { name: "시스템 설정 전환 설정 편집" }));
    const dialog = await screen.findByRole("dialog");
    await user.clear(within(dialog).getByLabelText("미리보기 대상 역할"));
    await user.click(within(dialog).getByRole("button", { name: "저장" }));

    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(api.bodies("PUT /admin/settings/bulk")).toEqual([
      {
        settings: [{ key: "ui.app.feature.system.settings.roles", value: "", expected_version: 7 }],
        reason: "",
      },
    ]);
  });

  it("refetches on conflict, preserves the draft, and blocks stale resubmission until the editor is reopened", async () => {
    const successToast = vi.spyOn(toast, "success");
    let conflicted = false;
    const api = mockApi({
      "GET /admin/settings/effective": () => ({
        ...effectiveSettings,
        settings: effectiveSettings.settings.map((setting) =>
          setting.key === "ui.app.feature.system.settings.status"
            ? { ...setting, value: conflicted ? "stable" : "legacy", version: conflicted ? 2 : 1 }
            : setting,
        ),
      }),
      "PUT /admin/settings/bulk": () => {
        conflicted = true;
        throw apiFailure("untrusted conflict detail", 409, "req-rollout-conflict");
      },
    });
    const user = userEvent.setup();
    renderPage("/system/settings?tab=console");
    await user.click(await screen.findByRole("button", { name: "시스템 설정 전환 설정 편집" }));
    const dialog = await screen.findByRole("dialog");
    await user.selectOptions(within(dialog).getByLabelText("전환 상태"), "preview");
    await user.type(within(dialog).getByLabelText("변경 사유"), "초안 유지");
    await user.click(within(dialog).getByRole("button", { name: "저장" }));

    expect(
      await within(dialog).findByText(/다른 작업자가 전환 설정을 변경해 저장하지 않았습니다/),
    ).toBeVisible();
    expect(within(dialog).getByLabelText("전환 상태")).toHaveValue("preview");
    expect(within(dialog).getByLabelText("변경 사유")).toHaveValue("초안 유지");
    expect(await within(dialog).findByText("요청 ID: req-rollout-conflict")).toBeVisible();
    expect(within(dialog).getByRole("button", { name: "저장" })).toBeDisabled();
    expect(screen.queryByText("untrusted conflict detail")).not.toBeInTheDocument();
    expect(api.bodies("PUT /admin/settings/bulk")).toHaveLength(1);
    expect(api.calls.filter((call) => call.key === "GET /admin/settings/effective")).toHaveLength(2);
    expect(successToast).not.toHaveBeenCalled();

    await user.click(within(dialog).getByRole("button", { name: "취소" }));
    const discard = await screen.findByRole("alertdialog");
    await user.click(within(discard).getByRole("button", { name: "변경 버리기" }));
    await user.click(screen.getByRole("button", { name: "시스템 설정 전환 설정 편집" }));
    const refreshedDialog = await screen.findByRole("dialog");
    expect(within(refreshedDialog).getByLabelText("전환 상태")).toHaveValue("stable");
    expect(within(refreshedDialog).getByRole("button", { name: "저장" })).toBeEnabled();
    expect(api.bodies("PUT /admin/settings/bulk")).toHaveLength(1);
  });

  it("reports committed settings awaiting runtime reload, refreshes their values and never resaves or announces success", async () => {
    const successToast = vi.spyOn(toast, "success");
    let stored = false;
    const api = mockApi({
      "GET /admin/settings/effective": () => ({
        ...effectiveSettings,
        this_pod: { ...effectiveSettings.this_pod, up_to_date: !stored },
        settings: effectiveSettings.settings.map((setting) =>
          stored && setting.key === "ui.app.feature.system.settings.status"
            ? { ...setting, value: "preview", version: 1 }
            : setting,
        ),
      }),
      "PUT /admin/settings/bulk": () => {
        stored = true;
        throw new AppError("untrusted reload detail", {
          kind: "http",
          status: 503,
          code: "setting_reload_pending",
          requestId: "req-rollout-pending",
        });
      },
    });
    const user = userEvent.setup();
    renderPage("/system/settings?tab=console");
    await user.click(await screen.findByRole("button", { name: "시스템 설정 전환 설정 편집" }));
    const dialog = await screen.findByRole("dialog");
    await user.selectOptions(within(dialog).getByLabelText("전환 상태"), "preview");
    await user.click(within(dialog).getByRole("button", { name: "저장" }));

    expect(await screen.findByText("설정은 저장됐으며 런타임 반영을 기다리고 있습니다.")).toBeVisible();
    expect(screen.getByText("요청 ID: req-rollout-pending")).toBeVisible();
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(screen.getByText("preview", { exact: true })).toBeVisible();
    expect(screen.queryByText("untrusted reload detail")).not.toBeInTheDocument();
    expect(api.bodies("PUT /admin/settings/bulk")).toHaveLength(1);
    expect(api.calls.filter((call) => call.key === "GET /admin/settings/effective")).toHaveLength(2);
    expect(successToast).not.toHaveBeenCalled();
  });

  it.each([403, 503])("keeps HTTP %i in the editor without claiming the batch was saved", async (status) => {
    const successToast = vi.spyOn(toast, "success");
    const api = mockApi({
      "GET /admin/settings/effective": () => effectiveSettings,
      "PUT /admin/settings/bulk": () => {
        throw apiFailure("untrusted server detail", status, "req-rollout-error");
      },
    });
    const user = userEvent.setup();
    renderPage("/system/settings?tab=console");
    await user.click(await screen.findByRole("button", { name: "시스템 설정 전환 설정 편집" }));
    const dialog = await screen.findByRole("dialog");
    await user.selectOptions(within(dialog).getByLabelText("전환 상태"), "preview");
    await user.click(within(dialog).getByRole("button", { name: "저장" }));

    expect(await within(dialog).findByText("요청 ID: req-rollout-error")).toBeVisible();
    expect(within(dialog).getByLabelText("전환 상태")).toHaveValue("preview");
    expect(screen.queryByText("설정은 저장됐으며 런타임 반영을 기다리고 있습니다.")).not.toBeInTheDocument();
    expect(screen.queryByText("untrusted server detail")).not.toBeInTheDocument();
    expect(api.bodies("PUT /admin/settings/bulk")).toHaveLength(1);
    expect(successToast).not.toHaveBeenCalled();
  });

  it.each([
    { scopes: ["admin:read"], canWrite: true, reason: "admin:write 권한이 필요합니다." },
    {
      scopes: ["admin:read", "admin:write"],
      canWrite: false,
      reason: "현재 역할은 이 설정 범주를 변경할 수 없습니다.",
    },
  ])("blocks rollout writes when permission is denied: $reason", async ({ scopes, canWrite, reason }) => {
    authState.scopes = scopes;
    const api = mockApi({
      "GET /admin/settings/effective": () => ({
        ...effectiveSettings,
        settings: effectiveSettings.settings.map((setting) => ({ ...setting, can_write: canWrite })),
      }),
    });
    const user = userEvent.setup();
    renderPage("/system/settings?tab=console");
    await user.click(await screen.findByRole("button", { name: "시스템 설정 전환 설정 편집" }));
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByText(reason)).toBeVisible();
    expect(within(dialog).getByLabelText("전환 상태")).toBeDisabled();
    expect(within(dialog).getByRole("button", { name: "저장" })).toBeDisabled();
    expect(api.calls.every((call) => call.key.startsWith("GET "))).toBe(true);
  });
});

describe("SystemSettingsPage — 시스템 오류", () => {
  it("restores the tab from the URL and clears the log after confirmation", async () => {
    const api = mockApi({
      "GET /admin/system-errors": () => ({
        errors: [
          {
            id: "err_1",
            component: "retention",
            error_message: "Retention rollup failed",
            created_at: "2026-09-06T10:00:00Z",
          },
        ],
      }),
      "POST /admin/system-errors/clear": () => ({ status: "cleared" }),
    });
    const user = userEvent.setup();
    renderPage("/system/settings?tab=errors");

    expect(await screen.findByText("Retention rollup failed")).toBeVisible();

    await user.click(screen.getByRole("button", { name: /전체 비우기/ }));
    const dialog = await screen.findByRole("dialog");
    await user.click(within(dialog).getByRole("button", { name: "전체 비우기" }));

    await waitFor(() =>
      expect(api.calls.some((call) => call.key === "POST /admin/system-errors/clear")).toBe(true),
    );
  });
});

describe("SystemSettingsPage — 데이터·알림 운영", () => {
  const retention = {
    request_days: 90,
    prompt_days: 30,
    response_days: 30,
    requests: 1200,
    prompts: 400,
    responses: 380,
    last_run_at: "2026-09-05T00:00:00Z",
    last_deleted: 12,
  };
  const fallback = {
    path: "/data/fallback.ndjson",
    exists: true,
    bytes: 2048,
    lines: 7,
    modified_at: "2026-09-06T00:00:00Z",
  };
  const notifications = {
    enabled: true,
    webhook_url: "https://mm.example.com/hooks/abcdefghijklmnop",
    channel: "ops",
    events: ["cost"],
    available_events: ["cost", "secret", "approval", "provider", "inquiry"],
  };

  it("names the opt-in inquiry event in Korean", async () => {
    mockApi({
      "GET /admin/retention": () => retention,
      "GET /admin/fallback": () => fallback,
      "GET /admin/notifications/mattermost": () => notifications,
    });
    renderPage("/system/settings?tab=operations");

    expect(await screen.findByRole("checkbox", { name: "새 문의" })).not.toBeChecked();
    expect(screen.getByRole("checkbox", { name: "비용 경보" })).toBeChecked();
  });

  it("runs the retention sweep with a reason and never shows the stored webhook", async () => {
    const api = mockApi({
      "GET /admin/retention": () => retention,
      "POST /admin/retention": () => retention,
      "GET /admin/fallback": () => fallback,
      "GET /admin/notifications/mattermost": () => notifications,
    });
    const user = userEvent.setup();
    renderPage("/system/settings?tab=operations");

    expect(await screen.findByText("/data/fallback.ndjson")).toBeVisible();
    expect(screen.getByText("웹훅 설정됨")).toBeVisible();
    expect(screen.queryByDisplayValue(notifications.webhook_url)).not.toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "지금 정리 실행" }));
    const dialog = await screen.findByRole("dialog");
    await user.type(within(dialog).getByLabelText(/변경 사유/), "월간 정리");
    await user.type(within(dialog).getByLabelText(/확인 문구/), "데이터 정리");
    await user.click(within(dialog).getByRole("button", { name: "정리 실행" }));

    await waitFor(() => expect(api.calls.some((call) => call.key === "POST /admin/retention")).toBe(true));
  });
});

describe("SystemSettingsPage — 변경 세트", () => {
  function changeSet(overrides: Record<string, unknown> = {}) {
    return {
      id: "cset_1",
      title: "ClickHouse 이전",
      description: "새 노드로 이전",
      status: "pending",
      items: [{ kind: "setting", key: "clickhouse.url", value: "http://ch2:8123", note: "" }],
      prior: [],
      canary_scope: "",
      created_by: "operator@example.com",
      created_at: "2026-09-05T00:00:00Z",
      updated_at: "2026-09-05T00:00:00Z",
      applied_at: "",
      ...overrides,
    };
  }

  const changeSets = { change_sets: [changeSet()] };

  async function openDetail(user: ReturnType<typeof userEvent.setup>) {
    await user.click(await screen.findByRole("button", { name: /상세/ }));
    return screen.findByRole("dialog");
  }

  it("creates a change set", async () => {
    const api = mockApi({
      "GET /admin/change-sets": () => changeSets,
      "POST /admin/change-sets": () => ({ id: "cset_2", status: "draft" }),
    });
    const user = userEvent.setup();
    renderPage("/system/settings?tab=changesets");

    expect(await screen.findByText("ClickHouse 이전")).toBeVisible();

    await user.click(screen.getByRole("button", { name: /새 변경 세트/ }));
    const dialog = await screen.findByRole("dialog");
    await user.type(within(dialog).getByLabelText(/제목/), "로그 보존 단축");
    await user.click(within(dialog).getByRole("button", { name: "만들기" }));

    await waitFor(() =>
      expect(api.bodies("POST /admin/change-sets")).toEqual([
        { title: "로그 보존 단축", description: "", canary_scope: "", items: [] },
      ]),
    );
  });

  it("shows the dry run comparison before anything is applied", async () => {
    mockApi({
      "GET /admin/change-sets": () => changeSets,
      "POST /admin/change-sets/cset_1/dryrun": () => ({
        change_set_id: "cset_1",
        status: "pending",
        checks: [
          {
            kind: "setting",
            key: "clickhouse.url",
            current: "http://clickhouse:8123",
            proposed: "http://ch2:8123",
            source: "db_setting",
            changed: true,
            valid: true,
            restart_required: true,
          },
        ],
        changed_count: 1,
        invalid_count: 0,
        restart_required: true,
        canary_scope: "",
        note: "setting 변경은 전역 적용입니다",
      }),
    });
    const user = userEvent.setup();
    renderPage("/system/settings?tab=changesets");

    const sheet = await openDetail(user);
    await user.click(within(sheet).getByRole("button", { name: "미리보기" }));

    expect(await within(sheet).findByText("변경 1건 · 오류 0건")).toBeVisible();
    expect(within(sheet).getByText("http://clickhouse:8123")).toBeVisible();
    expect(within(sheet).getByText("재시작 필요")).toBeVisible();
  });

  it("approves a pending change set with the reviewer note", async () => {
    const api = mockApi({
      "GET /admin/change-sets": () => changeSets,
      "GET /admin/settings/effective": () => effectiveSettings,
      "POST /admin/change-sets/cset_1/approve": () => changeSet({ status: "approved" }),
    });
    const user = userEvent.setup();
    renderPage("/system/settings?tab=changesets");

    const sheet = await openDetail(user);
    expect(within(sheet).getByRole("button", { name: "검토 제출" })).toBeDisabled();
    await user.click(within(sheet).getByRole("button", { name: "승인" }));

    const confirm = await screen.findByRole("dialog", { name: "변경 세트를 승인할까요?" });
    await user.type(within(confirm).getByLabelText(/변경 사유/), "용량 확보");
    await user.click(within(confirm).getByRole("button", { name: "승인" }));

    await waitFor(() =>
      expect(api.bodies("POST /admin/change-sets/cset_1/approve")).toEqual([{ note: "용량 확보" }]),
    );
  });

  it("applies an approved change set behind a danger confirmation", async () => {
    const api = mockApi({
      "GET /admin/change-sets": () => ({ change_sets: [changeSet({ status: "approved" })] }),
      "GET /admin/settings/effective": () => effectiveSettings,
      "POST /admin/change-sets/cset_1/apply": () => ({
        status: "applied",
        applied_count: 1,
        change_set: changeSet({ status: "applied" }),
      }),
    });
    const user = userEvent.setup();
    renderPage("/system/settings?tab=changesets");

    const sheet = await openDetail(user);
    await user.click(within(sheet).getByRole("button", { name: "적용" }));

    const confirm = await screen.findByRole("dialog", { name: "설정을 실제로 적용할까요?" });
    await user.click(within(confirm).getByRole("button", { name: "적용" }));
    expect(api.bodies("POST /admin/change-sets/cset_1/apply")).toHaveLength(0);

    await user.type(within(confirm).getByLabelText(/변경 사유/), "승인 완료");
    await user.type(within(confirm).getByLabelText(/확인 문구/), "cset_1");
    await user.click(within(confirm).getByRole("button", { name: "적용" }));

    await waitFor(() =>
      expect(api.bodies("POST /admin/change-sets/cset_1/apply")).toEqual([{ note: "승인 완료" }]),
    );
  });

  it("rolls back an applied change set", async () => {
    const api = mockApi({
      "GET /admin/change-sets": () => ({ change_sets: [changeSet({ status: "applied" })] }),
      "GET /admin/settings/effective": () => effectiveSettings,
      "POST /admin/change-sets/cset_1/rollback": () => ({
        status: "rolled_back",
        restored_count: 1,
        change_set: changeSet({ status: "rolled_back" }),
      }),
    });
    const user = userEvent.setup();
    renderPage("/system/settings?tab=changesets");

    const sheet = await openDetail(user);
    expect(within(sheet).getByRole("button", { name: "적용" })).toBeDisabled();
    await user.click(within(sheet).getByRole("button", { name: "되돌리기" }));

    const confirm = await screen.findByRole("dialog", { name: "적용 전 값으로 되돌릴까요?" });
    await user.type(within(confirm).getByLabelText(/변경 사유/), "성능 저하");
    await user.type(within(confirm).getByLabelText(/확인 문구/), "cset_1");
    await user.click(within(confirm).getByRole("button", { name: "되돌리기" }));

    await waitFor(() =>
      expect(api.bodies("POST /admin/change-sets/cset_1/rollback")).toEqual([{ note: "성능 저하" }]),
    );
  });

  it("deletes a change set and closes the detail panel", async () => {
    const api = mockApi({
      "GET /admin/change-sets": () => changeSets,
      "GET /admin/settings/effective": () => effectiveSettings,
      "DELETE /admin/change-sets/cset_1": () => ({ status: "deleted" }),
    });
    const user = userEvent.setup();
    renderPage("/system/settings?tab=changesets");

    const sheet = await openDetail(user);
    await user.click(within(sheet).getByRole("button", { name: "삭제" }));

    const confirm = await screen.findByRole("dialog", { name: "변경 세트를 삭제할까요?" });
    await user.type(within(confirm).getByLabelText(/변경 사유/), "중복 등록");
    await user.type(within(confirm).getByLabelText(/확인 문구/), "cset_1");
    await user.click(within(confirm).getByRole("button", { name: "삭제" }));

    await waitFor(() =>
      expect(api.calls.some((call) => call.key === "DELETE /admin/change-sets/cset_1")).toBe(true),
    );
  });

  it("disables every lifecycle action for a read-only operator", async () => {
    authState.scopes = ["admin:read"];
    mockApi({ "GET /admin/change-sets": () => changeSets });
    const user = userEvent.setup();
    renderPage("/system/settings?tab=changesets");

    const sheet = await openDetail(user);
    for (const label of ["검토 제출", "승인", "적용", "되돌리기", "삭제"]) {
      expect(within(sheet).getByRole("button", { name: label })).toBeDisabled();
    }
  });
});

describe("SystemSettingsPage — SSO", () => {
  const ssoConfig = {
    enabled: true,
    issuer_url: "https://keycloak.example.com/realms/main",
    client_id: "vibe-console",
    client_secret_set: true,
    redirect_uri: "https://gateway.example.com/auth/keycloak/callback",
    scopes: ["openid", "profile"],
    default_role: "viewer",
    role_claim: "roles",
    group_claim: "groups",
    allow_local_login: true,
    role_map: { "kc-admin": "admin" },
    role_map_default: { "kc-admin": "admin" },
    role_map_custom: true,
    source: "db",
    db_backed: true,
    updated_at: "2026-09-04T00:00:00Z",
    updated_by: "operator@example.com",
    version: 4,
  };

  const mcpOAuthStatus = {
    enabled: true,
    active: true,
    issuer: "https://keycloak.example.com/realms/main",
    client_id: "vibe-console",
    resource: "https://gateway.example.com/mcp",
    resource_source: "derived",
    gateway_resource: "https://gateway.example.com/mcp/gateway",
    metadata_url: "https://gateway.example.com/.well-known/oauth-protected-resource/mcp",
    audience: ["claude-mcp"],
    scopes: ["mcp:use"],
  };

  it("never echoes the client secret and confirms before saving", async () => {
    const api = mockApi({
      "GET /admin/sso/keycloak/config": () => ssoConfig,
      "GET /admin/mcp/oauth": () => mcpOAuthStatus,
      "GET /admin/roles": () => ({
        roles: [
          { role: "admin", description: "관리자", is_system: true },
          { role: "viewer", description: "조회자", is_system: true },
          { role: "custom_operator", description: "사용자 지정", is_system: false },
        ],
      }),
      "PUT /admin/sso/keycloak/config": () => undefined,
    });
    const user = userEvent.setup();
    renderPage("/system/settings?tab=sso");

    expect(await screen.findByText("설정됨 (표시하지 않음)")).toBeVisible();
    expect(screen.getByLabelText("클라이언트 비밀키")).toHaveValue("");
    expect(
      within(screen.getByLabelText("기본 역할")).getByRole("option", { name: "조회자 (viewer)" }),
    ).toHaveValue("viewer");
    expect(
      within(screen.getByLabelText("기본 역할")).getByRole("option", { name: "custom_operator" }),
    ).toHaveValue("custom_operator");

    await user.click(screen.getByRole("button", { name: "SSO 설정 저장" }));
    const dialog = await screen.findByRole("dialog");
    await user.click(within(dialog).getByRole("button", { name: "저장" }));

    await waitFor(() => expect(api.bodies("PUT /admin/sso/keycloak/config")).toHaveLength(1));
    const [body] = api.bodies("PUT /admin/sso/keycloak/config");
    expect(body).toMatchObject({
      enabled: true,
      issuer_url: "https://keycloak.example.com/realms/main",
      allow_local_login: true,
      role_map: { "kc-admin": "admin" },
      expected_version: 4,
    });
    expect(body).not.toHaveProperty("client_secret");
  });

  it("edits the department claim and team creation, and explains the override", async () => {
    const api = mockApi({
      "GET /admin/sso/keycloak/config": () => ({
        ...ssoConfig,
        department_claim: "attributes.department",
        department_create_teams: true,
      }),
      "GET /admin/mcp/oauth": () => mcpOAuthStatus,
      "GET /admin/roles": () => ({ roles: [] }),
      "PUT /admin/sso/keycloak/config": () => undefined,
    });
    const user = userEvent.setup();
    renderPage("/system/settings?tab=sso");

    expect(await screen.findByLabelText("부서 클레임 (Department Claim)")).toHaveValue(
      "attributes.department",
    );
    expect(
      screen.getByText("부서 값이 있으면 로그인할 때마다 사용자의 팀을 그 부서로 덮어씁니다."),
    ).toBeVisible();
    await user.click(screen.getByRole("switch", { name: "부서와 같은 팀이 없으면 새로 만들기" }));
    await user.click(screen.getByRole("button", { name: "SSO 설정 저장" }));
    const dialog = await screen.findByRole("dialog");
    await user.click(within(dialog).getByRole("button", { name: "저장" }));

    await waitFor(() => expect(api.bodies("PUT /admin/sso/keycloak/config")).toHaveLength(1));
    expect(api.bodies("PUT /admin/sso/keycloak/config")[0]).toMatchObject({
      department_claim: "attributes.department",
      department_create_teams: false,
    });
  });

  it("turns on using the Keycloak email without verification, with a warning and confirmation", async () => {
    const api = mockApi({
      "GET /admin/sso/keycloak/config": () => ({ ...ssoConfig, trust_email: false }),
      "GET /admin/mcp/oauth": () => mcpOAuthStatus,
      "GET /admin/roles": () => ({ roles: [] }),
      "PUT /admin/sso/keycloak/config": () => undefined,
    });
    const user = userEvent.setup();
    renderPage("/system/settings?tab=sso");

    const toggle = await screen.findByRole("switch", { name: "이메일 인증 없이 Keycloak 이메일 사용" });
    expect(toggle).not.toBeChecked();
    expect(screen.queryByText(/사내 서비스용: Keycloak 이메일을/)).not.toBeInTheDocument();
    await user.click(toggle);
    expect(screen.getByText(/사내 서비스용: Keycloak 이메일을/)).toBeVisible();
    await user.click(screen.getByRole("button", { name: "SSO 설정 저장" }));
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByText(/이메일 인증 없이 사용 켬/)).toBeVisible();
    await user.click(within(dialog).getByRole("button", { name: "저장" }));

    await waitFor(() => expect(api.bodies("PUT /admin/sso/keycloak/config")).toHaveLength(1));
    expect(api.bodies("PUT /admin/sso/keycloak/config")[0]).toMatchObject({ trust_email: true });
  });

  it("shows the MCP SSO card with the values a person copies, and why it is off", async () => {
    mockApi({
      "GET /admin/sso/keycloak/config": () => ssoConfig,
      "GET /admin/roles": () => ({ roles: [] }),
      "GET /admin/mcp/oauth": () => mcpOAuthStatus,
    });
    renderPage("/system/settings?tab=sso");

    expect(
      await screen.findByText("https://gateway.example.com/.well-known/oauth-protected-resource/mcp"),
    ).toBeVisible();
    expect(screen.getByText("https://gateway.example.com/mcp/gateway")).toBeVisible();
    expect(screen.getByText("claude-mcp")).toBeVisible();
    expect(screen.getByRole("link", { name: "MCP SSO 설정 열기" })).toHaveAttribute(
      "href",
      "/system/settings?tab=runtime&category=mcp",
    );
    expect(screen.queryByText("아직 SSO 토큰을 받지 않습니다.")).not.toBeInTheDocument();
  });

  it("explains an incomplete MCP SSO configuration", async () => {
    mockApi({
      "GET /admin/sso/keycloak/config": () => ssoConfig,
      "GET /admin/roles": () => ({ roles: [] }),
      "GET /admin/mcp/oauth": () => ({
        ...mcpOAuthStatus,
        active: false,
        reason:
          "Keycloak SSO 가 꺼져 있거나 발급자 주소(issuer)가 비어 있습니다. SSO 설정을 먼저 완성하세요.",
      }),
    });
    renderPage("/system/settings?tab=sso");

    expect(await screen.findByText("아직 SSO 토큰을 받지 않습니다.")).toBeVisible();
    expect(screen.getByText("켜졌지만 미완성")).toBeVisible();
  });
});

describe("SystemSettingsPage — 방문 추적", () => {
  const trackingStatus = {
    enabled: true,
    provider: "custom",
    active: true,
    include_admin: false,
    placement: "head",
    momento_proxy: false,
    allowed_hosts: [],
    violations: [
      {
        origin: "https://collect.tracker.example",
        directive: "connect-src",
        page: "/app/overview",
        count: 3,
        first_seen: "2026-09-13T00:00:00Z",
        last_seen: "2026-09-13T00:05:00Z",
        allowed: false,
      },
      {
        origin: "https://cdn.tracker.example",
        directive: "script-src-elem",
        page: "/app/",
        count: 1,
        first_seen: "2026-09-13T00:00:00Z",
        last_seen: "2026-09-13T00:01:00Z",
        allowed: true,
      },
    ],
  };

  it("lists blocked origins and allows one after reviewing the change", async () => {
    const api = mockApi({
      "GET /admin/tracking/violations": () => trackingStatus,
      "POST /admin/tracking/violations/allow": () => ({
        ...trackingStatus,
        allowed_hosts: ["https://collect.tracker.example"],
        violations: trackingStatus.violations.map((violation) => ({ ...violation, allowed: true })),
      }),
    });
    const user = userEvent.setup();
    renderPage("/system/settings?tab=tracking");

    expect(await screen.findByText("https://collect.tracker.example")).toBeVisible();
    expect(screen.getByText("직접 붙여넣은 스니펫")).toBeVisible();
    expect(screen.getByText("허용됨")).toBeVisible();
    expect(screen.getByRole("link", { name: "추적 설정 열기" })).toHaveAttribute(
      "href",
      "/system/settings?tab=runtime&category=tracking",
    );

    await user.click(screen.getByRole("button", { name: "https://collect.tracker.example 허용" }));
    expect(api.bodies("POST /admin/tracking/violations/allow")).toHaveLength(0);
    await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "출처 허용" }));

    await waitFor(() =>
      expect(api.bodies("POST /admin/tracking/violations/allow")).toEqual([
        { origin: "https://collect.tracker.example" },
      ]),
    );
  });

  it("explains an incomplete configuration and hides write actions without admin:write", async () => {
    authState.scopes = ["admin:read"];
    mockApi({
      "GET /admin/tracking/violations": () => ({
        enabled: true,
        provider: "momento",
        active: false,
        include_admin: false,
        placement: "head",
        momento_proxy: true,
        allowed_hosts: [],
        error: "tracking.momento_url and tracking.momento_site_id are required",
        violations: [],
      }),
    });
    renderPage("/system/settings?tab=tracking");

    expect(await screen.findByText("켜졌지만 미완성")).toBeVisible();
    expect(screen.getByText("tracking.momento_url and tracking.momento_site_id are required")).toBeVisible();
    expect(screen.getByText("차단된 출처가 없습니다.")).toBeVisible();
    expect(screen.getByRole("button", { name: /기록 비우기/ })).toBeDisabled();
  });
});

describe("SystemSettingsPage — 지식 캐시", () => {
  const snippets = {
    snippets: [
      {
        id: "coding-rules",
        name: "사내 코딩 규칙",
        content: "always use tabs",
        enabled: true,
        token_estimate: 120,
        use_count: 42,
        last_used_at: "2026-09-09T00:00:00Z",
      },
    ],
  };

  it("등록된 지식 항목과 참조 방법을 보여준다", async () => {
    mockApi({ "GET /admin/knowledge": () => snippets });
    renderPage("/system/settings?tab=knowledge");

    expect(await screen.findByText("사내 코딩 규칙")).toBeVisible();
    expect(screen.getByText("{{kb:coding-rules}}")).toBeVisible();
    expect(screen.getByText("120")).toBeVisible();
  });

  it("사용 중지는 PATCH 로 enabled 만 보낸다", async () => {
    const api = mockApi({
      "GET /admin/knowledge": () => snippets,
      "PATCH /admin/knowledge/coding-rules": () => ({ id: "coding-rules", status: "updated" }),
    });
    const user = userEvent.setup();
    renderPage("/system/settings?tab=knowledge");

    await user.click(await screen.findByRole("button", { name: "중지" }));
    expect(api.bodies("PATCH /admin/knowledge/coding-rules")).toEqual([{ enabled: false }]);
  });

  it("변경 권한이 없으면 등록과 삭제를 막고 사유를 알린다", async () => {
    authState.scopes = ["admin:read"];
    mockApi({ "GET /admin/knowledge": () => snippets });
    renderPage("/system/settings?tab=knowledge");

    // Wait for the row itself: the register button renders before the list resolves.
    expect(await screen.findByText("사내 코딩 규칙")).toBeVisible();
    expect(screen.getByRole("button", { name: /항목 등록/ })).toBeDisabled();
    expect(screen.getByRole("button", { name: /삭제/ })).toBeDisabled();
    expect(screen.getByText(/변경 권한\(admin:write\)이 없어/)).toBeVisible();
  });
});
