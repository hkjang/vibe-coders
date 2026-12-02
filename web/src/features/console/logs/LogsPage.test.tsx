import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import axe from "axe-core";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { logsFixture, usageFixture } from "@/features/console/common/fixtures";
import { renderConsole, setLanguage } from "@/features/console/common/test-utils";
import { apiClient } from "@/shared/api/client";
import { apiFailure, mockApi, type ApiHandler } from "@/test/api";

import { LogsPage } from "./LogsPage";

vi.mock("@/app/auth/AuthProvider", async () => {
  const { testAuth } = await import("@/test/auth");
  return {
    useAuth: () =>
      testAuth({
        role: "developer",
        scopes: ["chat:completion"],
        user: { id: "usr_1", name: "김개발", email: "dev@example.com", team_id: "platform" },
      }),
  };
});

vi.mock("sonner", () => ({ toast: { success: vi.fn(), error: vi.fn() } }));

const render = (route = "/console/logs") => renderConsole(<LogsPage />, "my.logs", route);
const handlers = (logs: ApiHandler = () => logsFixture): Record<string, ApiHandler> => ({
  "GET /me/logs": logs,
  "GET /me/usage": () => usageFixture,
});
const logQueries = (api: ReturnType<typeof mockApi>) =>
  api.calls.filter((call) => call.key === "GET /me/logs").map((call) => call.options.query);

describe("LogsPage", () => {
  beforeEach(() => setLanguage("ko"));

  it("lists requests with status, tokens, cost and latency — metadata only", async () => {
    const api = mockApi(handlers());
    const { container } = render();
    const table = await screen.findByRole("table", { name: "내 요청 로그" });
    const rows = within(table).getAllByRole("row");
    expect(rows).toHaveLength(4);
    expect(rows[1]).toHaveTextContent("성공 200");
    expect(rows[1]).toHaveTextContent("1,200 / 340");
    expect(rows[1]).toHaveTextContent("캐시 600");
    expect(rows[1]).toHaveTextContent("₩11.6");
    expect(rows[1]).toHaveTextContent("1.83s");
    expect(rows[2]).toHaveTextContent("차단 429");
    expect(rows[2]).toHaveTextContent("rate_limit_exceeded");
    expect(rows[3]).toHaveTextContent("오류 502");
    expect(logQueries(api)[0]).toEqual({ limit: 50 });
    expect(
      within(table).queryByRole("columnheader", { name: /프롬프트|질문|응답 내용/ }),
    ).not.toBeInTheDocument();
    const result = await axe.run(container);
    expect(result.violations).toEqual([]);
  });

  it("restores every filter from the URL and sends it to the API", async () => {
    const api = mockApi(handlers());
    render(
      "/console/logs?from=2026-11-01&to=2026-11-30&model=sample-large&status=error&api_key_id=key_laptop&q=req_sample",
    );
    await screen.findByRole("table", { name: "내 요청 로그" });
    expect(logQueries(api)[0]).toEqual({
      from: "2026-11-01",
      to: "2026-11-30",
      model: "sample-large",
      status: "error",
      key_id: "key_laptop",
      q: "req_sample",
      limit: 50,
    });
    expect(screen.getByLabelText("시작일")).toHaveValue("2026-11-01");
    expect(screen.getByRole("combobox", { name: "상태" })).toHaveValue("error");
    expect(screen.getByRole("searchbox", { name: "요청 ID" })).toHaveValue("req_sample");
  });

  it("writes filter changes to the URL and restarts paging", async () => {
    const api = mockApi(handlers());
    render("/console/logs?cursor=cursor_page_2");
    await screen.findByRole("table", { name: "내 요청 로그" });
    expect(logQueries(api)[0]).toEqual({ limit: 50, cursor: "cursor_page_2" });
    await userEvent.selectOptions(screen.getByRole("combobox", { name: "상태" }), "blocked");
    await waitFor(() => expect(logQueries(api).at(-1)).toEqual({ status: "blocked", limit: 50 }));
    await userEvent.type(screen.getByRole("searchbox", { name: "요청 ID" }), "req_x");
    // Typing alone does not query; submitting does.
    expect(logQueries(api).at(-1)).toEqual({ status: "blocked", limit: 50 });
    await userEvent.click(screen.getByRole("button", { name: "찾기" }));
    await waitFor(() => expect(logQueries(api).at(-1)).toEqual({ status: "blocked", q: "req_x", limit: 50 }));
  });

  it("pages forward and back with the server cursor", async () => {
    const api = mockApi(
      handlers((options) => {
        const cursor = (options.query as { cursor?: string }).cursor;
        return cursor === "cursor_page_2"
          ? { ...logsFixture, rows: [{ ...logsFixture.rows[0], id: "req_second_page" }], next_cursor: "" }
          : logsFixture;
      }),
    );
    render();
    await screen.findByRole("table", { name: "내 요청 로그" });
    const pager = screen.getByRole("navigation", { name: "로그 페이지" });
    expect(within(pager).getByRole("button", { name: "이전" })).toBeDisabled();
    await userEvent.click(within(pager).getByRole("button", { name: "다음" }));
    expect(await screen.findByText("req_second_page")).toBeVisible();
    expect(logQueries(api).at(-1)).toEqual({ limit: 50, cursor: "cursor_page_2" });
    expect(within(pager).getByRole("button", { name: "다음" })).toBeDisabled();
    await userEvent.click(within(pager).getByRole("button", { name: "이전" }));
    expect(await screen.findByText("req_sample_ok_0001")).toBeVisible();
    expect(logQueries(api).at(-1)).toEqual({ limit: 50 });
  });

  it("opens the receipt of a row and keeps it in the URL", async () => {
    const apiSpy = mockApi({
      ...handlers(),
      "GET /me/requests/req_sample_ok_0001/receipt": () => ({
        request_id: "req_sample_ok_0001",
        created_at: "2026-12-02T01:10:00Z",
        model: "sample-large",
        provider: "sample-provider",
        endpoint: "/v1/chat/completions",
        status_code: 200,
        latency_ms: 1830,
        tokens: { prompt: 1200, completion: 340, total: 1540, cached: 600 },
        cost_krw: 11.6,
      }),
    });
    render();
    await userEvent.click(await screen.findByRole("button", { name: "req_sample_ok_0001 영수증 열기" }));
    const dialog = await screen.findByRole("dialog", { name: "요청 영수증" });
    expect(await within(dialog).findByText("req_sample_ok_0001")).toBeVisible();
    expect(dialog).toHaveTextContent("원문 질문·응답은 포함하지 않습니다");
    expect(apiSpy.calls.map((call) => call.key)).toContain("GET /me/requests/req_sample_ok_0001/receipt");
  });

  it("downloads the CSV with the current filter", async () => {
    const api = mockApi(handlers());
    const file = vi.spyOn(apiClient, "file").mockResolvedValue({
      bytes: new TextEncoder().encode("id\n").buffer as ArrayBuffer,
      contentType: "text/csv",
      assertCurrent: () => undefined,
    });
    const createObjectURL = vi.fn(() => "blob:test");
    Object.defineProperty(URL, "createObjectURL", { configurable: true, value: createObjectURL });
    Object.defineProperty(URL, "revokeObjectURL", { configurable: true, value: vi.fn() });
    render("/console/logs?status=blocked&model=sample-small&cursor=cursor_page_2");
    await screen.findByRole("table", { name: "내 요청 로그" });
    await userEvent.click(screen.getByRole("button", { name: "CSV 내려받기" }));
    await waitFor(() => expect(file).toHaveBeenCalledTimes(1));
    // The export takes the filter, never the page cursor.
    expect(file.mock.calls[0]?.[1]).toMatchObject({
      query: { status: "blocked", model: "sample-small" },
      routeId: "my.logs",
    });
    await waitFor(() => expect(createObjectURL).toHaveBeenCalled());
    expect(api.calls.length).toBeGreaterThan(0);
  });

  it("tells an empty result with filters apart from an empty period and from a failure", async () => {
    mockApi(handlers(() => ({ ...logsFixture, rows: [], next_cursor: "" })));
    const first = render("/console/logs?status=error");
    expect(await screen.findByText("조건에 맞는 요청이 없습니다")).toBeVisible();
    expect(screen.getByRole("button", { name: "필터 지우기" })).toBeVisible();
    first.unmount();

    mockApi(handlers(() => ({ ...logsFixture, rows: [], next_cursor: "" })));
    const second = render();
    expect(await screen.findByText("이 기간에 보낸 요청이 없습니다")).toBeVisible();
    expect(screen.queryByRole("button", { name: "필터 지우기" })).not.toBeInTheDocument();
    second.unmount();

    mockApi(
      handlers(() => {
        throw apiFailure("boom", 500, "req_logs");
      }),
    );
    render();
    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent("로그 조회에 실패했습니다.");
    expect(alert).toHaveTextContent("req_logs");
  });

  it("still lists requests when the filter options cannot be loaded", async () => {
    mockApi({
      "GET /me/logs": () => logsFixture,
      "GET /me/usage": () => {
        throw apiFailure("boom", 500);
      },
    });
    render("/console/logs?model=sample-large");
    expect(await screen.findByRole("table", { name: "내 요청 로그" })).toBeVisible();
    // The filter from the link stays selected even without the option list.
    expect(screen.getByRole("combobox", { name: "모델" })).toHaveValue("sample-large");
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  it("renders in English", async () => {
    setLanguage("en");
    mockApi(handlers());
    render();
    const table = await screen.findByRole("table", { name: "My request log" });
    expect(within(table).getByText("OK 200")).toBeVisible();
    expect(within(table).getByText("Blocked 429")).toBeVisible();
    expect(screen.getByRole("button", { name: "Download CSV" })).toBeVisible();
    expect(screen.getByRole("combobox", { name: "Status" })).toBeVisible();
    expect(screen.getByRole("button", { name: "Next" })).toBeEnabled();
  });
});
