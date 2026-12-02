import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import axe from "axe-core";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { capacityFixture } from "@/features/console/common/fixtures";
import { renderConsole, setLanguage } from "@/features/console/common/test-utils";
import { apiFailure, mockApi } from "@/test/api";

import { parseCapacityHours } from "./capacity-model";
import { CapacityPage } from "./CapacityPage";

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

const render = (route = "/console/capacity") => renderConsole(<CapacityPage />, "my.capacity", route);

describe("CapacityPage", () => {
  beforeEach(() => setLanguage("ko"));

  it("shows per-model performance, headroom and the hourly chart", async () => {
    mockApi({ "GET /me/capacity": () => capacityFixture });
    const { container } = render();
    const table = await screen.findByRole("table", { name: "모델별 성능" });
    const rows = within(table).getAllByRole("row");
    expect(rows[1]).toHaveTextContent("sample-large");
    expect(rows[1]).toHaveTextContent("정상");
    expect(rows[1]).toHaveTextContent("900ms");
    expect(rows[1]).toHaveTextContent("2.40s");
    expect(rows[1]).toHaveTextContent("62.5");
    expect(rows[2]).toHaveTextContent("지연");
    // A value the server does not know is a dash, never 0.
    expect(within(rows[2] as HTMLElement).getAllByText("—")).toHaveLength(2);
    expect(screen.getByRole("meter", { name: "분당 요청 (RPM)" })).toHaveAttribute("aria-valuenow", "43");
    expect(screen.getByRole("img", { name: "시간대별 요청" })).toBeVisible();
    await userEvent.click(screen.getByRole("button", { name: "최대 RPM" }));
    expect(
      within(screen.getByRole("img", { name: "시간대별 최대 분당 요청" })).getByText("한도 60"),
    ).toBeInTheDocument();
    const result = await axe.run(container);
    expect(result.violations).toEqual([]);
  });

  it("syncs the window to the URL", async () => {
    const api = mockApi({ "GET /me/capacity": () => capacityFixture });
    render("/console/capacity?hours=72");
    await screen.findByRole("table", { name: "모델별 성능" });
    expect(api.calls[0]?.options.query).toEqual({ hours: 72 });
    expect(screen.getByRole("button", { name: "최근 72시간" })).toHaveAttribute("aria-pressed", "true");
    await userEvent.click(screen.getByRole("button", { name: "최근 168시간" }));
    await waitFor(() => expect(api.calls.at(-1)?.options.query).toEqual({ hours: 168 }));
    expect(parseCapacityHours("5")).toBe(24);
    expect(parseCapacityHours("168")).toBe(168);
  });

  it("explains missing headroom when rate limits are off", async () => {
    mockApi({
      "GET /me/capacity": () => ({
        ...capacityFixture,
        limits: { rpm: 0, tpm: 0, enabled: false },
        headroom: { rpm_ratio: null, tpm_ratio: null },
      }),
    });
    render();
    expect(await screen.findByText(/속도 제한이 꺼져 있어 비교할 한도가 없습니다/)).toBeVisible();
    expect(screen.queryByRole("meter")).not.toBeInTheDocument();
  });

  it("shows empty and error states", async () => {
    mockApi({ "GET /me/capacity": () => ({ ...capacityFixture, models: [], by_hour: [] }) });
    const first = render();
    expect(await screen.findByText("이 기간에 사용한 모델이 없습니다")).toBeVisible();
    first.unmount();
    mockApi({
      "GET /me/capacity": () => {
        throw apiFailure("boom", 500);
      },
    });
    render();
    expect(await screen.findByRole("alert")).toHaveTextContent("용량 조회에 실패했습니다.");
  });

  it("renders in English", async () => {
    setLanguage("en");
    mockApi({ "GET /me/capacity": () => capacityFixture });
    render();
    const table = await screen.findByRole("table", { name: "Performance by model" });
    expect(within(table).getByText("Healthy")).toBeVisible();
    expect(within(table).getByText("Degraded")).toBeVisible();
    expect(screen.getByRole("button", { name: "Last 24 hours" })).toBeVisible();
    expect(screen.getByRole("meter", { name: "Tokens per minute (TPM)" })).toBeVisible();
  });
});
