import { expect, test, type Page } from "@playwright/test";
import type axe from "axe-core";
import { installUserConsole } from "../fixtures/user-console-browser";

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

test("관리자 권한이 없는 사용자는 사용자 콘솔 사이드바로 시작한다", async ({ page }) => {
  const fixture = await installUserConsole(page);
  await page.goto("./");
  // The configured entry (/app/overview) is not permitted: the console dashboard is the home.
  await expect(page).toHaveURL(/\/app\/console$/u);
  const sidebar = page.getByRole("complementary", { name: "주 메뉴" });
  await expect(sidebar).toHaveClass(/console-sidebar/u);
  const names = (label?: string) =>
    (label ? sidebar.getByRole("list", { name: label, exact: true }) : sidebar.getByRole("list").first())
      .getByRole("link")
      .allTextContents();
  expect(await names()).toEqual(["대시보드", "플레이그라운드", "API 키"]);
  expect(await names("분석")).toEqual(["사용량", "비용", "용량", "로그"]);
  expect(await names("관리")).toEqual(["지출 한도", "속도 제한"]);
  expect(await names("도움")).toEqual(["공지", "피드백", "문의하기"]);
  await expect(sidebar.getByRole("link", { name: "문서", exact: true })).toHaveAttribute(
    "href",
    "/app/console/docs",
  );
  await expect(sidebar.getByRole("link", { name: "대시보드", exact: true })).toHaveAttribute(
    "aria-current",
    "page",
  );
  const card = sidebar.locator(".console-user");
  await expect(card).toContainText("공개 사용자");
  await expect(card).toContainText("개발자");
  await expect(card).toContainText("팀 public-team");
  // Screens outside the console stay reachable, folded away.
  const more = sidebar.getByRole("button", { name: "더 보기", exact: true });
  await expect(more).toHaveAttribute("aria-expanded", "false");
  await more.click();
  await expect(sidebar.getByRole("link", { name: "내 홈", exact: true })).toHaveAttribute("href", "/app/me");
  await expect(sidebar.getByText("즐겨찾기")).toHaveCount(0);
  await expect(page.getByRole("navigation", { name: "현재 위치" }).getByRole("link")).toHaveAttribute(
    "href",
    "/app/console",
  );
  expect(await violations(page)).toEqual([]);
  fixture.check();
});

test("사이드바에서 각 화면으로 이동하고 현재 위치를 표시한다", async ({ page }) => {
  const fixture = await installUserConsole(page);
  await page.goto("console");
  const sidebar = page.getByRole("complementary", { name: "주 메뉴" });
  const breadcrumb = page.getByRole("navigation", { name: "현재 위치" });
  for (const [link, path, heading] of [
    ["사용량", "/app/console/usage", "사용량"],
    ["비용", "/app/console/cost", "비용"],
    ["용량", "/app/console/capacity", "용량"],
    ["로그", "/app/console/logs", "로그"],
    ["지출 한도", "/app/console/limits", "지출 한도"],
    ["속도 제한", "/app/console/rate-limits", "속도 제한"],
    ["대시보드", "/app/console", "공개 사용자님, 환영합니다"],
  ] as const) {
    await sidebar.getByRole("link", { name: link, exact: true }).click();
    await expect(page).toHaveURL((url) => url.pathname === path);
    await expect(page.getByRole("heading", { level: 1 })).toContainText(heading);
    await expect(sidebar.getByRole("link", { name: link, exact: true })).toHaveAttribute(
      "aria-current",
      "page",
    );
    await expect(sidebar.locator('a[aria-current="page"]')).toHaveCount(1);
    await expect(breadcrumb.locator('[aria-current="page"]')).toHaveText(link);
  }
  // The other console screens are linked from the same sidebar.
  for (const [link, path] of [
    ["플레이그라운드", "/app/console/playground"],
    ["API 키", "/app/console/keys"],
    ["공지", "/app/console/notices"],
    ["피드백", "/app/console/feedback"],
    ["문의하기", "/app/console/contact"],
  ] as const) {
    await expect(sidebar.getByRole("link", { name: link, exact: true })).toHaveAttribute("href", path);
  }
  fixture.check();
});

test("언어를 바꾸면 셸과 화면이 영어로 바뀌고 새로고침 뒤에도 유지된다", async ({ page }) => {
  const fixture = await installUserConsole(page);
  await page.goto("console/usage");
  const sidebar = page.getByRole("complementary");
  await sidebar.getByRole("group", { name: "언어" }).getByRole("button", { name: "English" }).click();
  await expect(page.locator("html")).toHaveAttribute("lang", "en");
  await expect(sidebar.getByRole("link", { name: "Usage", exact: true })).toHaveAttribute(
    "aria-current",
    "page",
  );
  await expect(sidebar.getByRole("link", { name: "Spend limits", exact: true })).toBeVisible();
  await expect(page.getByRole("heading", { level: 1 })).toContainText("Usage");
  await expect(page.getByRole("region", { name: "Totals for the period" })).toContainText("47.9K");
  await expect(page.getByRole("navigation", { name: "Breadcrumb" })).toContainText("My console");
  await page.reload();
  await expect(page.locator("html")).toHaveAttribute("lang", "en");
  await expect(page.getByRole("heading", { level: 1 })).toContainText("Usage");
  expect(await violations(page)).toEqual([]);
  // The display settings menu offers the same choice.
  await page.getByLabel("Display settings", { exact: true }).click();
  await page.getByRole("combobox", { name: "Language", exact: true }).selectOption("ko");
  await expect(page.locator("html")).toHaveAttribute("lang", "ko");
  await expect(page.getByRole("heading", { level: 1 })).toContainText("사용량");
  fixture.check();
});

test("테마를 바꾸면 바로 적용되고 새로고침 뒤에도 유지된다", async ({ page }) => {
  const fixture = await installUserConsole(page);
  await page.emulateMedia({ colorScheme: "light" });
  await page.goto("console");
  const theme = page.getByRole("complementary").getByRole("group", { name: "테마" });
  await expect(page.locator("html")).toHaveAttribute("data-theme", "light");
  await expect(theme.getByRole("button", { name: "밝게" })).toHaveAttribute("aria-pressed", "true");
  await theme.getByRole("button", { name: "어둡게" }).click();
  await expect(page.locator("html")).toHaveAttribute("data-theme", "dark");
  await expect(theme.getByRole("button", { name: "어둡게" })).toHaveAttribute("aria-pressed", "true");
  expect(await violations(page)).toEqual([]);
  await page.reload();
  await expect(page.locator("html")).toHaveAttribute("data-theme", "dark");
  await theme.getByRole("button", { name: "밝게" }).click();
  await expect(page.locator("html")).toHaveAttribute("data-theme", "light");
  fixture.check();
});

test("접은 사이드바에서도 이동·언어·테마를 쓸 수 있다", async ({ page }) => {
  const fixture = await installUserConsole(page);
  await page.goto("console");
  const sidebar = page.getByRole("complementary");
  await sidebar.getByRole("button", { name: "사이드바 접기" }).click();
  await expect(sidebar).toHaveAttribute("data-collapsed", "true");
  await expect.poll(async () => (await sidebar.boundingBox())?.width).toBeLessThan(90);
  await sidebar.getByRole("link", { name: "로그", exact: true }).click();
  await expect(page.getByRole("heading", { level: 1 })).toContainText("로그");
  await sidebar.getByRole("button", { name: /^테마:/u }).click();
  await expect(page.locator("html")).toHaveAttribute("data-theme", /dark|light/u);
  expect(await violations(page)).toEqual([]);
  await sidebar.getByRole("button", { name: "사이드바 펼치기" }).click();
  await expect(sidebar).toHaveAttribute("data-collapsed", "false");
  fixture.check();
});

test("360px에서 메뉴는 서랍으로 열리고 가로 넘침이 없다", async ({ page }) => {
  const fixture = await installUserConsole(page);
  await page.setViewportSize({ width: 360, height: 740 });
  await page.goto("console");
  await expect(page.getByRole("heading", { level: 1 })).toContainText("환영합니다");
  expect(await overflow(page)).toBeLessThanOrEqual(0);
  const trigger = page.getByRole("button", { name: "탐색 메뉴 열기" });
  await trigger.click();
  const drawer = page.getByRole("dialog", { name: "주 메뉴" });
  await expect(drawer.getByRole("link", { name: "사용량", exact: true })).toBeVisible();
  await expect(drawer.getByRole("group", { name: "언어" })).toBeVisible();
  await expect(drawer.locator(".console-user")).toContainText("공개 사용자");
  expect(await violations(page)).toEqual([]);
  await drawer.getByRole("link", { name: "비용", exact: true }).click();
  await expect(drawer).toBeHidden();
  await expect(page.getByRole("heading", { level: 1 })).toContainText("비용");
  await trigger.click();
  await page.keyboard.press("Escape");
  await expect(drawer).toBeHidden();
  await expect(trigger).toBeFocused();
  expect(await overflow(page)).toBeLessThanOrEqual(0);
  fixture.check();
});

test("키보드만으로 사이드바를 지나 화면을 연다", async ({ page }) => {
  const fixture = await installUserConsole(page);
  await page.goto("console");
  await page.getByRole("link", { name: "본문으로 건너뛰기" }).focus();
  await page.keyboard.press("Tab");
  const sidebar = page.getByRole("complementary");
  await expect(sidebar.getByRole("link", { name: "대시보드", exact: true })).toBeFocused();
  await page.keyboard.press("Tab");
  await page.keyboard.press("Tab");
  await page.keyboard.press("Tab");
  await expect(sidebar.getByRole("button", { name: "분석", exact: true })).toBeFocused();
  await page.keyboard.press("Tab");
  await expect(sidebar.getByRole("link", { name: "사용량", exact: true })).toBeFocused();
  await page.keyboard.press("Enter");
  await expect(page.getByRole("heading", { level: 1 })).toContainText("사용량");
  fixture.check();
});
