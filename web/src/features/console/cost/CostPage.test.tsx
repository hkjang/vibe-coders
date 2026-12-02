import { screen, within } from "@testing-library/react";
import axe from "axe-core";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { emptyUsageFixture, usageFixture } from "@/features/console/common/fixtures";
import { renderConsole, setLanguage } from "@/features/console/common/test-utils";
import { apiFailure, mockApi } from "@/test/api";

import { CostPage } from "./CostPage";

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

const render = (route = "/console/cost") => renderConsole(<CostPage />, "my.cost", route);

describe("CostPage", () => {
  beforeEach(() => setLanguage("ko"));

  it("shows the total, the comparison, the daily average and the breakdowns", async () => {
    mockApi({ "GET /me/usage": () => usageFixture });
    const { container } = render("/console/cost?days=7");
    const stats = await screen.findByRole("region", { name: "비용 요약" });
    expect(within(stats).getByText("₩184,300")).toBeVisible();
    expect(within(stats).getByText("▲ 22.9% · 이전 기간 대비")).toBeVisible();
    expect(within(stats).getByText("₩150,000")).toBeVisible();
    // 184,300 / 7 days
    expect(within(stats).getByText("₩26,329")).toBeVisible();
    expect(within(stats).getByText("7일 기준")).toBeVisible();
    expect(screen.queryByText(/월말 예상/)).not.toBeInTheDocument();
    expect(screen.getByRole("img", { name: "일별 비용" })).toBeVisible();
    const ranked = screen.getByRole("list", { name: "모델별 비용 순위" });
    expect(within(ranked).getAllByRole("listitem")[0]).toHaveTextContent("sample-large");
    const table = screen.getByRole("table", { name: "모델별 비용과 단가" });
    expect(within(table).getByText("81.4%")).toBeVisible();
    expect(within(table).getByText("₩4,000 · ₩20,000")).toBeVisible();
    expect(within(screen.getByRole("table", { name: "키별 비용" })).getByText("₩160,000")).toBeVisible();
    const result = await axe.run(container);
    expect(result.violations).toEqual([]);
  });

  it("says clearly when a model has no registered price", async () => {
    mockApi({ "GET /me/usage": () => usageFixture });
    render();
    const note = await screen.findByText("단가가 등록되지 않은 모델 1개");
    expect(note.closest("[role=status]")).toHaveTextContent("sample-local");
    expect(note.closest("[role=status]")).toHaveTextContent("0으로 집계될 수 있어");
    const table = screen.getByRole("table", { name: "모델별 비용과 단가" });
    expect(within(table).getByText("단가 미등록")).toBeVisible();
  });

  it("has no price note when every model is priced", async () => {
    mockApi({
      "GET /me/usage": () => ({
        ...usageFixture,
        by_model: usageFixture.by_model.filter((row) => row.price),
      }),
    });
    render();
    await screen.findByRole("region", { name: "비용 요약" });
    expect(screen.queryByText(/단가가 등록되지 않은/)).not.toBeInTheDocument();
  });

  it("shows empty and error states", async () => {
    mockApi({ "GET /me/usage": () => ({ ...emptyUsageFixture, has_keys: true }) });
    const first = render();
    expect(await screen.findByText("이 기간에 보낸 요청이 없습니다")).toBeVisible();
    first.unmount();
    mockApi({
      "GET /me/usage": () => {
        throw apiFailure("boom", 503, "req_cost");
      },
    });
    render();
    expect(await screen.findByRole("alert")).toHaveTextContent("비용 조회에 실패했습니다.");
  });

  it("renders in English", async () => {
    setLanguage("en");
    mockApi({ "GET /me/usage": () => usageFixture });
    render();
    const stats = await screen.findByRole("region", { name: "Cost summary" });
    expect(within(stats).getByText("Total cost")).toBeVisible();
    expect(within(stats).getByText("Daily average")).toBeVisible();
    expect(screen.getByText("1 model(s) without a registered price")).toBeVisible();
    expect(screen.getByRole("table", { name: "Cost by key" })).toBeVisible();
  });
});
