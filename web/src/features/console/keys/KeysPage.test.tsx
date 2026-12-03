import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { renderConsole, useEnglish, useKorean } from "@/features/console/docs/console-test-support";
import { apiFailure, mockApi, type ApiHandler } from "@/test/api";

import { KeysPage } from "./KeysPage";

vi.mock("@/app/auth/AuthProvider", async () => {
  const { testAuth } = await import("@/test/auth");
  return {
    useAuth: () => testAuth({ role: "developer", scopes: ["chat:completion"], user: { id: "usr_1" } }),
  };
});
vi.mock("sonner", () => ({ toast: { success: vi.fn(), error: vi.fn(), info: vi.fn(), warning: vi.fn() } }));

const keys = {
  role: "developer",
  grantable_scopes: ["chat:completion", "models:read"],
  api_keys: [
    {
      id: "key_1",
      name: "노트북",
      status: "active",
      scopes: ["chat:completion"],
      user_id: "usr_1",
      expires_at: "",
      created_at: "2026-11-01T00:00:00Z",
    },
  ],
};

function open(extra: Readonly<Record<string, ApiHandler>> = {}, readOnly = false) {
  const api = mockApi({
    "GET /me/keys": () => keys,
    "GET /me/sessions": () => ({ current_session_id: "s1", sessions: [{ id: "s1", current: true }] }),
    "GET /me/onboarding-pack": (options) => ({
      client: (options.query as { client: string }).client,
      base_url: "https://gateway.example/v1",
      mcp_url: "https://gateway.example/mcp/gateway",
      available_models: ["public-balanced"],
      recommended_models: ["public-fast"],
      scopes: [],
    }),
    ...extra,
  });
  renderConsole(<KeysPage />, "my.keys", { route: "/console/keys", readOnly });
  return api;
}

beforeEach(() => {
  useKorean();
});

describe("API 키 화면", () => {
  it("기존 셀프 서비스 키 패널을 그대로 싣고, 이 화면에서도 발급·수정·폐기가 열려 있다", async () => {
    open();
    expect(screen.getByRole("heading", { level: 1, name: "API 키" })).toBeInTheDocument();
    expect(await screen.findByText("노트북")).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "내 API 키" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "키 발급" })).toBeEnabled();
    expect(screen.getByRole("button", { name: "권한 수정" })).toBeEnabled();
    expect(screen.getByRole("button", { name: "폐기" })).toBeEnabled();
    expect(
      screen.queryByText("이 작업을 소유한 화면의 접근 설정을 확인할 수 없습니다."),
    ).not.toBeInTheDocument();
  });

  it("키 사용법에 서버가 알려 준 기본 주소와 curl 예제를 보여 준다", async () => {
    const api = open();
    const usage = (await screen.findByRole("heading", { name: "키 사용법" })).closest("section");
    expect(usage).not.toBeNull();
    const card = within(usage as HTMLElement);
    expect(await card.findByText("https://gateway.example/v1")).toBeInTheDocument();
    const example = card.getByRole("region", { name: "curl 예제" });
    expect(example).toHaveTextContent("curl https://gateway.example/v1/chat/completions");
    expect(example).toHaveTextContent('-H "Authorization: Bearer <YOUR_API_KEY>"');
    expect(example).toHaveTextContent('"model": "public-fast"');
    expect(card.getByRole("link", { name: "문서 더 보기" })).toHaveAttribute("href", "/console/docs");
    expect(api.calls.find((call) => call.key === "GET /me/onboarding-pack")?.options.query).toEqual({
      client: "openai-sdk",
    });
  });

  it("셀프 서비스 키가 꺼져 있으면 그 경고가 그대로 보인다", async () => {
    open({
      "GET /me/keys": () => {
        throw apiFailure("not found", 404);
      },
    });
    expect(await screen.findByText("셀프 서비스 키 발급이 꺼져 있습니다.")).toBeInTheDocument();
    expect(screen.getByText("SELF_SERVICE_KEYS_ENABLED=true")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "키 발급" })).not.toBeInTheDocument();
    expect(await screen.findByRole("heading", { name: "키 사용법" })).toBeInTheDocument();
  });

  it("읽기 전용 화면에서는 키 변경 버튼이 잠긴다", async () => {
    open({}, true);
    expect(await screen.findByText("노트북")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "키 발급" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "폐기" })).toBeDisabled();
  });

  it("주소를 확인하지 못하면 콘솔을 연 주소로 예제를 만들고 그렇게 알린다", async () => {
    open({
      "GET /me/onboarding-pack": () => {
        throw apiFailure("boom", 500);
      },
    });
    expect(await screen.findByText(/서버에서 주소를 확인하지 못해/u)).toBeInTheDocument();
    const usage = screen.getByRole("heading", { name: "키 사용법" }).closest("section") as HTMLElement;
    expect(within(usage).getByText("미확인")).toBeInTheDocument();
    expect(screen.getByRole("region", { name: "curl 예제" })).toHaveTextContent(
      `curl ${window.location.origin}/v1/chat/completions`,
    );
  });

  it("키마다 누가 발급했는지 보여 주고, 이전 서버의 키는 기록 없음으로 읽는다", async () => {
    open({
      "GET /me/keys": () => ({
        ...keys,
        api_keys: [
          ...keys.api_keys,
          {
            id: "key_2",
            name: "관리자 발급 키",
            status: "active",
            scopes: [],
            expires_at: "",
            user_id: "usr_1",
            created_at: "2026-11-02T00:00:00Z",
            created_by: "usr_admin",
            created_by_label: "홍길동 (admin@example.com)",
            created_via: "admin_console",
          },
          {
            id: "key_3",
            name: "교체 키",
            status: "active",
            scopes: [],
            expires_at: "",
            user_id: "usr_1",
            created_at: "2026-11-03T00:00:00Z",
            created_by: "usr_1",
            created_via: "rotation",
            rotated_from: "key_1",
          },
        ],
      }),
    });
    const item = (name: string) => screen.getByText(name).closest("li") as HTMLElement;
    expect(await screen.findByText("관리자 발급 키")).toBeInTheDocument();
    expect(
      within(item("관리자 발급 키")).getByText(/발급: 관리자 홍길동 \(admin@example.com\)/u),
    ).toBeVisible();
    expect(within(item("노트북")).getByText("발급: 기록 없음")).toBeVisible();
    expect(within(item("교체 키")).getByText(/발급: 직접 교체/u)).toHaveTextContent("교체 전 키: key_1");
  });

  it("영어로 전환하면 이 화면이 더한 부분이 영어로 나온다", async () => {
    useEnglish();
    open();
    expect(screen.getByRole("heading", { level: 1, name: "API keys" })).toBeInTheDocument();
    expect(await screen.findByRole("heading", { name: "Using a key" })).toBeInTheDocument();
    expect(screen.getByRole("region", { name: "curl example" })).toBeInTheDocument();
    await userEvent.hover(screen.getByRole("button", { name: "Copy base URL" }));
    expect(screen.getByRole("link", { name: "More in Docs" })).toBeInTheDocument();
  });
});
