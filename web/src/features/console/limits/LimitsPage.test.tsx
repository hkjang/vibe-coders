import { screen, within } from "@testing-library/react";
import axe from "axe-core";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { emptyLimitsFixture, limitsFixture } from "@/features/console/common/fixtures";
import { renderConsole, setLanguage } from "@/features/console/common/test-utils";
import { apiFailure, mockApi } from "@/test/api";

import { blockReasonLabel, quotaScopeLabel } from "./limits-model";
import { LimitsPage } from "./LimitsPage";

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

const render = () => renderConsole(<LimitsPage />, "my.spend_limits", "/console/limits");

describe("LimitsPage", () => {
  beforeEach(() => setLanguage("ko"));

  it("shows month spend, projection, quotas as meters, key ceilings, team budgets and blocks", async () => {
    mockApi({ "GET /me/limits": () => limitsFixture });
    const { container } = render();
    const stats = await screen.findByRole("region", { name: "이번 달" });
    expect(within(stats).getByText("₩12,400")).toBeVisible();
    expect(within(stats).getByText("₩192,200")).toBeVisible();
    expect(within(stats).getByText("31일 중 2일째 · Asia/Seoul")).toBeVisible();
    expect(screen.getByText("전체 사용자")).toBeVisible();
    expect(screen.getByText("팀 platform")).toBeVisible();
    const tokens = screen.getByRole("meter", { name: "토큰" });
    expect(tokens).toHaveAttribute("aria-valuenow", "21");
    expect(tokens).toHaveAttribute("aria-valuetext", "10,500,000 / 50,000,000");
    const amount = screen.getByRole("meter", { name: "금액" });
    expect(amount).toHaveAttribute("aria-valuenow", "91");
    expect(amount.closest(".console-meter")).toHaveAttribute("data-tone", "warning");
    const keys = screen.getByRole("table", { name: "키별 제한" });
    expect(within(keys).getByText("₩500")).toBeVisible();
    expect(within(keys).getByText("제한 없음")).toBeVisible();
    expect(screen.getByRole("meter", { name: "지출" })).toHaveAttribute("aria-valuenow", "17");
    expect(
      within(screen.getByRole("table", { name: "최근 차단된 요청" })).getByText("사용량 한도 초과"),
    ).toBeVisible();
    expect(screen.queryByText("설정된 한도 없음")).not.toBeInTheDocument();
    const result = await axe.run(container);
    expect(result.violations).toEqual([]);
  });

  it("explains who sets limits when none is configured", async () => {
    mockApi({ "GET /me/limits": () => emptyLimitsFixture });
    render();
    expect(await screen.findByRole("heading", { name: "설정된 한도 없음" })).toBeVisible();
    expect(screen.getByText(/한도는 관리자가 전체·팀·키 단위로 설정하며/)).toBeVisible();
    expect(screen.getByText("최근 차단된 요청이 없습니다.")).toBeVisible();
    expect(screen.queryByRole("meter")).not.toBeInTheDocument();
  });

  it("shows an error state without inventing limits", async () => {
    mockApi({
      "GET /me/limits": () => {
        throw apiFailure("boom", 500, "req_limits");
      },
    });
    render();
    expect(await screen.findByRole("alert")).toHaveTextContent("지출 한도 조회에 실패했습니다.");
    expect(screen.queryByText("설정된 한도 없음")).not.toBeInTheDocument();
  });

  it("renders in English", async () => {
    setLanguage("en");
    mockApi({ "GET /me/limits": () => limitsFixture });
    render();
    expect(await screen.findByRole("region", { name: "This month" })).toBeVisible();
    expect(screen.getByText("Team platform")).toBeVisible();
    expect(screen.getByRole("meter", { name: "Tokens" })).toBeVisible();
    expect(screen.getByText("Usage limit exceeded")).toBeVisible();
  });

  it("names scopes and block reasons, and passes unknown ones through", () => {
    const ko = (korean: string) => korean;
    expect(quotaScopeLabel({ scope: "api_key", scope_label: "노트북" }, ko)).toBe("API 키 노트북");
    expect(quotaScopeLabel({ scope: "ip", scope_label: "10.0.0.1" }, ko)).toBe("IP 10.0.0.1");
    expect(quotaScopeLabel({ scope: "new_scope", scope_label: "" }, ko)).toBe("new_scope");
    expect(blockReasonLabel("some_new_reason", ko)).toBe("some_new_reason");
    expect(blockReasonLabel("", ko)).toBe("—");
  });
});
