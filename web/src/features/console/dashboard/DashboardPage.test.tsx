import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import axe from "axe-core";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { emptyUsageFixture, usageFixture } from "@/features/console/common/fixtures";
import { renderConsole, setLanguage } from "@/features/console/common/test-utils";
import { apiFailure, mockApi } from "@/test/api";

import { DashboardPage } from "./DashboardPage";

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

const render = () => renderConsole(<DashboardPage />, "my.dashboard", "/console");

describe("DashboardPage", () => {
  beforeEach(() => setLanguage("ko"));

  it("greets the user and shows the last 30 days", async () => {
    const api = mockApi({ "GET /me/usage": () => usageFixture });
    const { container } = render();
    expect(screen.getByRole("heading", { level: 1 })).toHaveTextContent("김개발님, 환영합니다");
    const stats = await screen.findByRole("region", { name: "최근 30일 요약" });
    expect(await within(stats).findByText("4.8만")).toBeVisible();
    expect(within(stats).getByText("40.0%")).toBeVisible();
    expect(api.calls[0]?.options.query).toEqual({ days: 30 });
    for (const [name, href] of [
      ["API 키", "/console/keys"],
      ["사용량", "/console/usage"],
      ["플레이그라운드", "/console/playground"],
    ] as const) {
      expect(screen.getByRole("link", { name: new RegExp("^" + name) })).toHaveAttribute("href", href);
    }
    const table = screen.getByRole("table", { name: "모델별 최근 30일 사용량" });
    // Sorted by total tokens, largest first.
    expect(within(table).getAllByRole("rowheader")[0]).toHaveTextContent("sample-large");
    expect(within(table).getByText("단가 미등록")).toBeVisible();
    expect(screen.queryByText("먼저 API 키를 만드세요")).not.toBeInTheDocument();
    const result = await axe.run(container);
    expect(result.violations).toEqual([]);
  });

  it("sorts the model table from its headers", async () => {
    mockApi({ "GET /me/usage": () => usageFixture });
    render();
    const table = await screen.findByRole("table", { name: "모델별 최근 30일 사용량" });
    const tokens = within(table).getByRole("columnheader", { name: /총 토큰/ });
    expect(tokens).toHaveAttribute("aria-sort", "descending");
    await userEvent.click(within(tokens).getByRole("button"));
    expect(tokens).toHaveAttribute("aria-sort", "ascending");
    expect(within(table).getAllByRole("rowheader")[0]).toHaveTextContent("sample-local");
    await userEvent.click(within(table).getByRole("button", { name: /모델/ }));
    expect(
      within(table)
        .getAllByRole("rowheader")
        .map((cell) => cell.textContent),
    ).toEqual(["sample-largesample-provider", "sample-local", "sample-smallsample-provider"]);
  });

  it("asks a user without keys to create one and shows dashes, not zeros", async () => {
    mockApi({ "GET /me/usage": () => emptyUsageFixture });
    render();
    expect(await screen.findByRole("heading", { name: "먼저 API 키를 만드세요" })).toBeVisible();
    expect(screen.getByRole("link", { name: "API 키 만들기" })).toHaveAttribute("href", "/console/keys");
    const stats = screen.getByRole("region", { name: "최근 30일 요약" });
    expect(within(stats).getAllByText("—")).toHaveLength(4);
    expect(screen.getByText("최근 30일 동안 사용한 모델이 없습니다")).toBeVisible();
  });

  it("keeps the page usable when usage cannot be loaded", async () => {
    let fail = true;
    mockApi({
      "GET /me/usage": () => {
        if (fail) throw apiFailure("internal detail", 500, "req_dash");
        return usageFixture;
      },
    });
    render();
    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent("모델별 사용량 조회에 실패했습니다.");
    expect(alert).toHaveTextContent("req_dash");
    expect(alert).not.toHaveTextContent("internal detail");
    expect(screen.getByRole("link", { name: /^사용량/ })).toBeVisible();
    fail = false;
    await userEvent.click(within(alert).getByRole("button", { name: "다시 시도" }));
    expect(await screen.findByRole("table", { name: "모델별 최근 30일 사용량" })).toBeVisible();
  });

  it("renders in English", async () => {
    setLanguage("en");
    mockApi({ "GET /me/usage": () => usageFixture });
    render();
    expect(screen.getByRole("heading", { level: 1 })).toHaveTextContent("Welcome, 김개발");
    const stats = await screen.findByRole("region", { name: "Summary of the last 30 days" });
    expect(await within(stats).findByText("47.9K")).toBeVisible();
    expect(screen.getByRole("heading", { name: "Get started" })).toBeVisible();
    expect(screen.getByRole("table", { name: "Usage by model in the last 30 days" })).toBeVisible();
    expect(screen.getByText("No price")).toBeVisible();
  });
});
