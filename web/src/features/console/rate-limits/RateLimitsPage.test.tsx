import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import axe from "axe-core";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { rateLimitsFixture, unlimitedRateLimitsFixture } from "@/features/console/common/fixtures";
import { renderConsole, setLanguage } from "@/features/console/common/test-utils";
import { apiFailure, mockApi } from "@/test/api";

import { RateLimitsPage } from "./RateLimitsPage";
import { retryExample } from "./retry-example";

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

const render = () => renderConsole(<RateLimitsPage />, "my.rate_limits", "/console/rate-limits");

describe("RateLimitsPage", () => {
  beforeEach(() => setLanguage("ko"));

  it("shows limits, request sizes, per-key usage, peaks and throttles", async () => {
    mockApi({ "GET /me/rate-limits": () => rateLimitsFixture });
    const { container } = render();
    const stats = await screen.findByRole("region", { name: "현재 한도와 관측치" });
    expect(within(stats).getByText("60")).toBeVisible();
    expect(within(stats).getByText("200,000")).toBeVisible();
    expect(within(stats).getByText("관측 최대 41")).toBeVisible();
    expect(within(stats).getByText("2")).toBeVisible();
    expect(within(stats).getByText("9")).toBeVisible();
    expect(screen.getByText("10 MB")).toBeVisible();
    expect(screen.getByText("8,192")).toBeVisible();
    expect(screen.getByRole("meter", { name: "노트북 분당 요청" })).toHaveAttribute(
      "aria-valuetext",
      "12 / 60",
    );
    const chart = screen.getByRole("img", { name: "시간대별 최대 분당 요청" });
    expect(within(chart).getByText("한도 60")).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "분당 토큰" }));
    expect(screen.getByRole("img", { name: "시간대별 최대 분당 토큰" })).toBeVisible();
    expect(screen.queryByText("속도 제한이 꺼져 있습니다.")).not.toBeInTheDocument();
    const result = await axe.run(container);
    expect(result.violations).toEqual([]);
  });

  it("shows a limit an administrator set for the caller and a key's own override", async () => {
    const [laptop, ci] = rateLimitsFixture.keys;
    mockApi({
      "GET /me/rate-limits": () => ({
        ...rateLimitsFixture,
        limits: { ...rateLimitsFixture.limits, rpm: 20, rpm_source: "user", user_rpm: 20 },
        keys: [
          { ...laptop, rpm: 20, tpm: 200_000, rpm_source: "user", tpm_source: "default" },
          { ...ci, rpm: 5, tpm: 200_000, rpm_source: "api_key", tpm_source: "default" },
        ],
        user_cap: { rpm: 20, tpm: 0, current_rpm: 12, current_tpm: 48_000 },
      }),
    });
    render();
    expect(await screen.findByText("관리자가 내 계정에 정한 한도가 있습니다.")).toBeVisible();
    expect(screen.getByText(/내 모든 키를 합쳐 분당 20 요청/u)).toBeVisible();
    expect(screen.getByRole("meter", { name: "CI 분당 요청" })).toHaveAttribute("aria-valuetext", "0 / 5");
  });

  it("explains the 429 response and offers a copyable retry example", async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText } });
    mockApi({ "GET /me/rate-limits": () => rateLimitsFixture });
    render();
    expect(await screen.findByText("x-ratelimit-remaining-requests")).toBeVisible();
    expect(screen.getByText(/오류 코드는 rate_limit_exceeded/)).toBeVisible();
    expect(screen.getByLabelText("재시도 예제 코드")).toHaveTextContent("Retry-After");
    await userEvent.click(screen.getByRole("button", { name: "예제 복사" }));
    expect(writeText).toHaveBeenCalledWith(retryExample);
    expect(await screen.findByRole("button", { name: "복사됨" })).toBeVisible();
    // The example reads the key from the environment; no key material is on the page.
    expect(retryExample).toContain('os.environ["GATEWAY_API_KEY"]');
  });

  it("says 제한 없음 when limits are off", async () => {
    mockApi({ "GET /me/rate-limits": () => unlimitedRateLimitsFixture });
    render();
    const stats = await screen.findByRole("region", { name: "현재 한도와 관측치" });
    expect(within(stats).getAllByText("제한 없음")).toHaveLength(2);
    expect(screen.getByText("속도 제한이 꺼져 있습니다.")).toBeVisible();
    expect(screen.queryByRole("meter")).not.toBeInTheDocument();
    expect(screen.queryByText("한도 60")).not.toBeInTheDocument();
  });

  it("shows empty observations and an error state", async () => {
    mockApi({
      "GET /me/rate-limits": () => ({
        ...rateLimitsFixture,
        keys: [],
        observed: { window_hours: 24, peak_rpm: 0, peak_tpm: 0, peak_at: "", by_hour: [] },
      }),
    });
    const first = render();
    expect(await screen.findByText(/관측치가 없습니다/)).toBeVisible();
    expect(screen.getByText("활성 API 키가 없습니다.")).toBeVisible();
    first.unmount();
    mockApi({
      "GET /me/rate-limits": () => {
        throw apiFailure("boom", 500);
      },
    });
    render();
    expect(await screen.findByRole("alert")).toHaveTextContent("속도 제한 조회에 실패했습니다.");
  });

  it("renders in English", async () => {
    setLanguage("en");
    mockApi({ "GET /me/rate-limits": () => unlimitedRateLimitsFixture });
    render();
    const stats = await screen.findByRole("region", { name: "Current limits and observed peaks" });
    expect(within(stats).getAllByText("Unlimited")).toHaveLength(2);
    expect(screen.getByText("Rate limits are off.")).toBeVisible();
    expect(screen.getByRole("button", { name: "Copy example" })).toBeVisible();
    expect(screen.getByRole("heading", { name: "When you exceed a limit" })).toBeVisible();
  });
});
