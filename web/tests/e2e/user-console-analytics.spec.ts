import { expect, test, type Page } from "@playwright/test";
import type axe from "axe-core";
import { consoleUsage, installUserConsole } from "../fixtures/user-console-browser";

// Install the audit before navigation so the production CSP stays in force.
test.beforeEach(async ({ page }) => {
  await page.addInitScript({ path: "node_modules/axe-core/axe.min.js" });
});

async function violations(page: Page) {
  return page.evaluate(async () => {
    // Let finite transitions settle so colours are read at rest, but never wait forever:
    // a transition on an element that is not painted (a collapsed or hidden control)
    // can stay pending and its promise never settles.
    await Promise.race([
      Promise.all(
        document
          .getAnimations()
          .filter((a) => a.effect?.getTiming().iterations !== Infinity)
          .map((a) => a.finished.catch(() => undefined)),
      ),
      new Promise((resolve) => setTimeout(resolve, 1_500)),
    ]);
    const result = await (window as unknown as { axe: typeof axe }).axe.run(document);
    return result.violations.map((entry) => ({
      id: entry.id,
      impact: entry.impact,
      count: entry.nodes.length,
    }));
  });
}

const overflow = (page: Page) =>
  page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);

test("대시보드는 최근 30일 요약과 시작하기, 모델 표를 보여 준다", async ({ page }) => {
  const fixture = await installUserConsole(page);
  await page.goto("console");
  await expect(page.getByRole("heading", { level: 1 })).toContainText("공개 사용자님, 환영합니다");
  const stats = page.getByRole("region", { name: "최근 30일 요약" });
  await expect(stats).toContainText("4.8만");
  await expect(stats).toContainText("40.0%");
  const table = page.getByRole("table", { name: "모델별 최근 30일 사용량" });
  await expect(table.getByRole("rowheader").first()).toContainText("public-large");
  await expect(table).toContainText("단가 미등록");
  await table.getByRole("button", { name: /요청/u }).click();
  await table.getByRole("button", { name: /요청/u }).click();
  await expect(table.getByRole("rowheader").first()).toContainText("public-local");
  expect(fixture.reads.find((read) => read.path === "/me/usage")?.query).toEqual({ days: "30" });
  expect(await violations(page)).toEqual([]);
  await page.getByRole("link", { name: /^플레이그라운드 내 키/u }).click();
  await expect(page).toHaveURL(/\/app\/console\/playground$/u);
  fixture.check();
});

test("키가 없는 사용자에게는 키 만들기를 먼저 안내한다", async ({ page }) => {
  const fixture = await installUserConsole(page);
  fixture.state.usage = {
    ...consoleUsage,
    has_keys: false,
    totals: { ...consoleUsage.totals, requests: 0, input_tokens: 0, output_tokens: 0, cache_hit_rate: null },
    by_model: [],
    by_key: [],
    by_day_model: [],
  };
  await page.goto("console");
  await expect(page.getByRole("heading", { name: "먼저 API 키를 만드세요" })).toBeVisible();
  await expect(page.getByRole("region", { name: "최근 30일 요약" }).getByText("—")).toHaveCount(4);
  await expect(page.getByText("최근 30일 동안 사용한 모델이 없습니다")).toBeVisible();
  await page.getByRole("link", { name: "API 키 만들기" }).click();
  await expect(page).toHaveURL(/\/app\/console\/keys$/u);
  fixture.check();
});

test("사용량은 기간·모델·키를 주소에 두고 새로고침 뒤에도 복원한다", async ({ page }) => {
  const fixture = await installUserConsole(page);
  await page.goto("console/usage");
  await expect(page.getByRole("region", { name: "기간 합계" })).toContainText("4.8만");
  await expect(page.getByRole("img", { name: "일별 토큰", exact: true })).toBeVisible();
  await page.getByRole("button", { name: "최근 7일" }).click();
  await page.getByRole("combobox", { name: "모델" }).selectOption("public-small");
  await page.getByRole("combobox", { name: "API 키" }).selectOption("public-key-ci");
  await expect
    .poll(() => new URL(page.url()).search)
    .toBe("?days=7&model=public-small&api_key_id=public-key-ci");
  await expect
    .poll(() => fixture.reads.filter((read) => read.path === "/me/usage").at(-1)?.query)
    .toEqual({ days: "7", model: "public-small", key_id: "public-key-ci" });
  await page.reload();
  await expect(page.getByRole("button", { name: "최근 7일" })).toHaveAttribute("aria-pressed", "true");
  await expect(page.getByRole("combobox", { name: "모델" })).toHaveValue("public-small");
  await expect(page.getByRole("combobox", { name: "API 키" })).toHaveValue("public-key-ci");
  await page
    .getByRole("group", { name: "그래프 지표" })
    .getByRole("button", { name: "요청", exact: true })
    .click();
  await expect(page.getByRole("img", { name: "일별 요청", exact: true })).toBeVisible();
  // The chart's numbers are available as a table without a pointer.
  await page.getByText("표로 보기").first().click();
  await expect(page.getByRole("table", { name: "일별 요청" })).toContainText("1/1");
  expect(await violations(page)).toEqual([]);
  fixture.check();
});

test("사용량 조회 실패는 빈 화면과 구분하고 다시 시도로 복구한다", async ({ page }) => {
  const fixture = await installUserConsole(page);
  fixture.state.usageStatus = 500;
  await page.goto("console/usage");
  const alert = page.getByRole("alert");
  await expect(alert).toContainText("사용량 조회에 실패했습니다.");
  await expect(alert).not.toContainText("public failure");
  await expect(page.getByText("이 기간에 보낸 요청이 없습니다")).toHaveCount(0);
  fixture.state.usageStatus = 200;
  await alert.getByRole("button", { name: "다시 시도" }).click();
  await expect(page.getByRole("region", { name: "기간 합계" })).toContainText("4.8만");
  fixture.check();
});

test("비용은 합계·이전 기간·일 평균과 단가 미등록 안내를 보여 준다", async ({ page }) => {
  const fixture = await installUserConsole(page);
  await page.goto("console/cost");
  const stats = page.getByRole("region", { name: "비용 요약" });
  await expect(stats).toContainText("₩184,300");
  await expect(stats).toContainText("▲ 22.9% · 이전 기간 대비");
  await expect(stats).toContainText("₩6,143");
  await expect(page.getByText("단가가 등록되지 않은 모델 1개")).toBeVisible();
  await expect(page.getByRole("img", { name: "일별 비용", exact: true })).toBeVisible();
  const models = page.getByRole("table", { name: "모델별 비용과 단가" });
  await expect(models).toContainText("81.4%");
  await expect(models).toContainText("₩4,000 · ₩20,000");
  await expect(page.getByRole("table", { name: "키별 비용" })).toContainText("₩160,000");
  expect(await violations(page)).toEqual([]);
  fixture.check();
});

test("용량은 조회 범위를 주소에 두고 한도 대비 여유를 보여 준다", async ({ page }) => {
  const fixture = await installUserConsole(page);
  await page.goto("console/capacity");
  const table = page.getByRole("table", { name: "모델별 성능" });
  await expect(table).toContainText("정상");
  await expect(table).toContainText("지연");
  await expect(page.getByRole("meter", { name: "분당 요청 (RPM)" })).toHaveAttribute("aria-valuenow", "65");
  await page.getByRole("button", { name: "최근 72시간" }).click();
  await expect.poll(() => new URL(page.url()).searchParams.get("hours")).toBe("72");
  await expect
    .poll(() => fixture.reads.filter((read) => read.path === "/me/capacity").at(-1)?.query)
    .toEqual({ hours: "72" });
  await page.getByRole("button", { name: "최대 RPM" }).click();
  await expect(page.getByRole("img", { name: "시간대별 최대 분당 요청", exact: true })).toContainText(
    "한도 60",
  );
  expect(await violations(page)).toEqual([]);
  fixture.check();
});

test("로그는 필터와 페이지를 주소에 두고 영수증과 CSV를 제공한다", async ({ page }) => {
  const fixture = await installUserConsole(page);
  await page.goto("console/logs");
  const table = page.getByRole("table", { name: "내 요청 로그" });
  await expect(table.getByRole("row")).toHaveCount(51);
  await expect(table).toContainText("성공 200");
  expect(await violations(page)).toEqual([]);

  const pager = page.getByRole("navigation", { name: "로그 페이지" });
  await pager.getByRole("button", { name: "다음" }).click();
  await expect(table).toContainText("public-request-050");
  await expect.poll(() => new URL(page.url()).searchParams.get("cursor")).toBe("public-cursor-50");
  await page.reload();
  await expect(table).toContainText("public-request-050");
  await pager.getByRole("button", { name: "처음" }).click();
  await expect(table).toContainText("public-request-000");
  await pager.getByRole("button", { name: "다음" }).click();
  await expect(table).toContainText("public-request-050");
  await pager.getByRole("button", { name: "이전" }).click();
  await expect(table).toContainText("public-request-000");

  await page.getByRole("combobox", { name: "상태" }).selectOption("blocked");
  await expect(table).toContainText("차단 429");
  await expect(table).not.toContainText("성공 200");
  await page.getByRole("searchbox", { name: "요청 ID" }).fill("public-request-01");
  await page.getByRole("button", { name: "찾기" }).click();
  await expect.poll(() => new URL(page.url()).search).toBe("?status=blocked&q=public-request-01");
  await expect(table.getByRole("row")).toHaveCount(3);
  await page.reload();
  await expect(page.getByRole("combobox", { name: "상태" })).toHaveValue("blocked");
  await expect(page.getByRole("searchbox", { name: "요청 ID" })).toHaveValue("public-request-01");
  await expect(table.getByRole("row")).toHaveCount(3);

  const downloading = page.waitForEvent("download");
  await page.getByRole("button", { name: "CSV 내려받기" }).click();
  expect((await downloading).suggestedFilename()).toBe("my-requests.csv");
  expect(fixture.reads.find((read) => read.path === "/me/logs.csv")?.query).toEqual({
    status: "blocked",
    q: "public-request-01",
  });

  const opener = page.getByRole("button", { name: "public-request-010 영수증 열기" });
  await opener.click();
  const dialog = page.getByRole("dialog", { name: "요청 영수증" });
  await expect(dialog).toContainText("public-request-010");
  await expect.poll(() => new URL(page.url()).searchParams.get("receipt")).toBe("public-request-010");
  await page.reload();
  await expect(dialog).toContainText("public-request-010");
  await dialog.getByRole("button", { name: "패널 닫기" }).click();
  await expect(dialog).toBeHidden();
  expect(new URL(page.url()).searchParams.has("receipt")).toBe(false);
  fixture.check();
});

test("지출 한도는 한도별 사용량을 보여 주고, 없으면 누가 설정하는지 알려 준다", async ({ page }) => {
  const fixture = await installUserConsole(page);
  await page.goto("console/limits");
  await expect(page.getByRole("region", { name: "이번 달" })).toContainText("₩184,300");
  await expect(page.getByRole("meter", { name: "토큰" })).toHaveAttribute("aria-valuenow", "21");
  await expect(page.getByRole("meter", { name: "금액" })).toHaveAttribute("aria-valuenow", "91");
  await expect(page.getByRole("table", { name: "키별 제한" })).toContainText("₩500");
  await expect(page.getByRole("table", { name: "최근 차단된 요청" })).toContainText("사용량 한도 초과");
  expect(await violations(page)).toEqual([]);
  fixture.state.limits = {
    timezone: "Asia/Seoul",
    month: { spent_krw: 0, projected_krw: 0, requests: 0, day_of_month: 30, days_in_month: 31 },
    quotas: [],
    keys: [],
    team_budgets: [],
    blocked: { last_30d: 0, recent: [] },
  };
  await page.reload();
  await expect(page.getByRole("heading", { name: "설정된 한도 없음" })).toBeVisible();
  await expect(page.getByText(/한도는 관리자가 전체·팀·키 단위로 설정하며/u)).toBeVisible();
  expect(await violations(page)).toEqual([]);
  fixture.check();
});

test("속도 제한은 한도와 관측치, 429 안내와 복사할 수 있는 예제를 보여 준다", async ({ page, context }) => {
  await context.grantPermissions(["clipboard-read", "clipboard-write"]);
  const fixture = await installUserConsole(page);
  await page.goto("console/rate-limits");
  const stats = page.getByRole("region", { name: "현재 한도와 관측치" });
  await expect(stats).toContainText("관측 최대 41");
  await expect(page.getByRole("meter", { name: "노트북 분당 요청" })).toHaveAttribute(
    "aria-valuetext",
    "12 / 60",
  );
  await expect(page.getByRole("img", { name: "시간대별 최대 분당 요청", exact: true })).toContainText(
    "한도 60",
  );
  await expect(page.getByText("x-ratelimit-remaining-requests")).toBeVisible();
  await page.getByRole("button", { name: "예제 복사" }).click();
  await expect(page.getByRole("button", { name: "복사됨" })).toBeVisible();
  expect(await page.evaluate(() => navigator.clipboard.readText())).toContain("Retry-After");
  expect(await violations(page)).toEqual([]);
  fixture.state.rateLimits = {
    limits: { rpm: 0, tpm: 0, enabled: false },
    request: { max_request_bytes: 0, max_messages: 0, max_output_tokens: 0 },
    keys: [],
    observed: { window_hours: 24, peak_rpm: 0, peak_tpm: 0, peak_at: "", by_hour: [] },
    throttled: { last_24h: 0, last_7d: 0 },
  };
  await page.reload();
  await expect(page.getByText("속도 제한이 꺼져 있습니다.")).toBeVisible();
  await expect(stats.getByText("제한 없음")).toHaveCount(2);
  fixture.check();
});

for (const theme of ["light", "dark"] as const) {
  test(`360px ${theme} 화면에서 모든 분석 화면이 가로로 넘치지 않는다`, async ({ page }) => {
    const fixture = await installUserConsole(page);
    await page.emulateMedia({ colorScheme: theme });
    await page.setViewportSize({ width: 360, height: 740 });
    for (const [path, ready] of [
      ["console", page.getByRole("table", { name: "모델별 최근 30일 사용량" })],
      ["console/usage", page.getByRole("img", { name: "일별 토큰", exact: true })],
      ["console/cost", page.getByRole("img", { name: "일별 비용", exact: true })],
      ["console/capacity", page.getByRole("table", { name: "모델별 성능" })],
      ["console/logs", page.getByRole("table", { name: "내 요청 로그" })],
      ["console/limits", page.getByRole("table", { name: "키별 제한" })],
      ["console/rate-limits", page.getByLabel("재시도 예제 코드")],
    ] as const) {
      await page.goto(path);
      await expect(ready).toBeVisible();
      await expect(page.locator("html")).toHaveAttribute("data-theme", theme);
      expect(await overflow(page), path).toBeLessThanOrEqual(0);
      expect(await violations(page), path).toEqual([]);
    }
    fixture.check();
  });
}
