import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import axe from "axe-core";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { emptyUsageFixture, usageFixture } from "@/features/console/common/fixtures";
import { renderConsole, setLanguage } from "@/features/console/common/test-utils";
import { apiFailure, mockApi } from "@/test/api";

import { UsagePage } from "./UsagePage";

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

const render = (route = "/console/usage") => renderConsole(<UsagePage />, "my.usage", route);

describe("UsagePage", () => {
  beforeEach(() => setLanguage("ko"));

  it("shows totals, charts and both tables", async () => {
    mockApi({ "GET /me/usage": () => usageFixture });
    const { container } = render();
    const stats = await screen.findByRole("region", { name: "기간 합계" });
    expect(within(stats).getByText("4.8만")).toBeVisible();
    expect(within(stats).getAllByText(/이전 기간 대비/)).toHaveLength(4);
    expect(within(stats).getByText("▲ 19.8% · 이전 기간 대비")).toBeVisible();
    expect(screen.getByRole("img", { name: "일별 토큰" })).toBeVisible();
    expect(screen.getByRole("img", { name: "모델별 일별 토큰" })).toBeVisible();
    // Cached input is part of the input: the chart splits it out instead of adding it on top.
    const legend = screen.getByRole("list", { name: "일별 토큰 범례" });
    expect(within(legend).getByText("입력 (캐시 제외)")).toBeVisible();
    expect(
      within(screen.getByRole("table", { name: "모델별 사용량" })).getAllByRole("rowheader"),
    ).toHaveLength(3);
    expect(within(screen.getByRole("table", { name: "키별 사용량" })).getByText("노트북")).toBeVisible();
    const result = await axe.run(container);
    expect(result.violations).toEqual([]);
  });

  it("switches the daily chart to requests", async () => {
    mockApi({ "GET /me/usage": () => usageFixture });
    render();
    await userEvent.click(await screen.findByRole("button", { name: "요청", pressed: false }));
    expect(screen.getByRole("img", { name: "일별 요청" })).toBeVisible();
    expect(screen.queryByRole("list", { name: "일별 요청 범례" })).not.toBeInTheDocument();
  });

  it("keeps period, model and key in the URL and sends them to the API", async () => {
    const api = mockApi({ "GET /me/usage": () => usageFixture });
    render("/console/usage?days=7&model=sample-small&api_key_id=key_ci");
    await screen.findByRole("region", { name: "기간 합계" });
    expect(api.calls.map((call) => call.options.query)).toContainEqual({
      days: 7,
      model: "sample-small",
      key_id: "key_ci",
    });
    expect(screen.getByRole("button", { name: "최근 7일" })).toHaveAttribute("aria-pressed", "true");
    expect(screen.getByRole("combobox", { name: "모델" })).toHaveValue("sample-small");
    await userEvent.click(screen.getByRole("button", { name: "최근 90일" }));
    await waitFor(() =>
      expect(api.calls.map((call) => call.options.query)).toContainEqual({
        days: 90,
        model: "sample-small",
        key_id: "key_ci",
      }),
    );
    await userEvent.selectOptions(screen.getByRole("combobox", { name: "API 키" }), "");
    await waitFor(() =>
      expect(api.calls.map((call) => call.options.query)).toContainEqual({ days: 90, model: "sample-small" }),
    );
  });

  it("ignores a period the screen does not offer", async () => {
    const api = mockApi({ "GET /me/usage": () => usageFixture });
    render("/console/usage?days=365");
    await screen.findByRole("region", { name: "기간 합계" });
    expect(api.calls.every((call) => (call.options.query as { days: number }).days === 30)).toBe(true);
  });

  it("tells an empty period apart from a failure and from a user without keys", async () => {
    mockApi({ "GET /me/usage": () => ({ ...emptyUsageFixture, has_keys: true }) });
    const first = render();
    expect(await screen.findByText("이 기간에 보낸 요청이 없습니다")).toBeVisible();
    expect(screen.queryByText("아직 API 키가 없습니다.")).not.toBeInTheDocument();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    first.unmount();

    mockApi({ "GET /me/usage": () => emptyUsageFixture });
    const second = render();
    expect(await screen.findByText("아직 API 키가 없습니다.")).toBeVisible();
    second.unmount();

    mockApi({
      "GET /me/usage": () => {
        throw apiFailure("boom", 500, "req_usage");
      },
    });
    render();
    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent("사용량 조회에 실패했습니다.");
    expect(alert).toHaveTextContent("req_usage");
    expect(screen.queryByText("이 기간에 보낸 요청이 없습니다")).not.toBeInTheDocument();
  });

  it("keeps the last result on screen when a refresh fails", async () => {
    let fail = false;
    mockApi({
      "GET /me/usage": () => {
        if (fail) throw apiFailure("boom");
        return usageFixture;
      },
    });
    const { client } = render();
    await screen.findByRole("region", { name: "기간 합계" });
    fail = true;
    await client.refetchQueries();
    expect(await screen.findByText("최신 정보를 불러오지 못했습니다.")).toBeVisible();
    expect(screen.getByRole("region", { name: "기간 합계" })).toBeVisible();
  });

  it("renders in English", async () => {
    setLanguage("en");
    mockApi({ "GET /me/usage": () => usageFixture });
    render();
    expect(screen.getByRole("heading", { level: 1 })).toHaveTextContent("Usage");
    const stats = await screen.findByRole("region", { name: "Totals for the period" });
    expect(within(stats).getByText("47.9K")).toBeVisible();
    expect(within(stats).getByText("▲ 19.8% · vs previous period")).toBeVisible();
    expect(screen.getByRole("img", { name: "Tokens per day" })).toBeVisible();
    expect(screen.getByRole("table", { name: "Usage by key" })).toBeVisible();
    expect(screen.getByRole("button", { name: "Last 7 days" })).toBeVisible();
  });
});
