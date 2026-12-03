import { expect, test, type Page } from "@playwright/test";
import type axe from "axe-core";
import { installUserConsole } from "../fixtures/user-console-browser";

// An administrator viewing the console as a user (docs/USER_CONSOLE_DESIGN.md §6).
// Every response is synthetic.

test.beforeEach(async ({ page }) => {
  await page.addInitScript({ path: "node_modules/axe-core/axe.min.js" });
});

async function violations(page: Page) {
  return page.evaluate(async () => {
    // Bounded: a transition on an element that is not painted can stay pending forever.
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

const sidebar = (page: Page) => page.getByRole("complementary", { name: "주 메뉴" });
const modeBar = (page: Page) => page.getByRole("region", { name: "사용자 모드" });

async function enterUserMode(page: Page) {
  await page.getByRole("button", { name: "사용자 모드로 보기" }).click();
  await expect(modeBar(page)).toBeVisible();
}

test("관리자는 사용자 모드로 전환해 사용자 콘솔을 보고 관리자 모드로 돌아온다", async ({ page }) => {
  const fixture = await installUserConsole(page, { admin: {} });
  await page.goto("./");
  await expect(page).toHaveURL(/\/app\/overview$/u);
  await expect(sidebar(page)).not.toHaveClass(/console-sidebar/u);
  await expect(modeBar(page)).toHaveCount(0);

  await enterUserMode(page);
  await expect(page).toHaveURL(/\/app\/console$/u);
  await expect(sidebar(page)).toHaveClass(/console-sidebar/u);
  await expect(modeBar(page)).toContainText("사용자 모드로 보는 중");
  await expect(modeBar(page).getByRole("combobox", { name: "미리 볼 역할" })).toHaveValue("developer");
  await expect(sidebar(page).getByRole("link", { name: "플레이그라운드", exact: true })).toBeVisible();
  // The previewed role's card, and the account's own data.
  await expect(sidebar(page).locator(".console-user")).toContainText("개발자");
  await expect(page.getByRole("heading", { level: 1 })).toContainText("공개 관리자님, 환영합니다");
  await expect(page.getByRole("navigation", { name: "현재 위치" }).getByRole("link")).toHaveAttribute(
    "href",
    "/app/console",
  );
  expect(fixture.previewRequests).toContain("developer");

  // The help says whose data this is and that changes apply to the own account.
  await modeBar(page).getByLabel("사용자 모드 안내", { exact: true }).click();
  await expect(modeBar(page)).toContainText("내 계정의 데이터로 보여 줍니다.");
  await expect(modeBar(page)).toContainText("내 계정에 그대로 적용됩니다");
  await page.keyboard.press("Escape");
  expect(await violations(page)).toEqual([]);

  await modeBar(page).getByRole("button", { name: "관리자 모드로 돌아가기" }).click();
  await expect(modeBar(page)).toHaveCount(0);
  await expect(sidebar(page)).not.toHaveClass(/console-sidebar/u);
  await expect(sidebar(page).getByRole("link", { name: /^통합 현황/u })).toBeVisible();
  fixture.check();
});

test("역할을 바꾸면 메뉴가 그 역할에 맞게 바뀐다", async ({ page }) => {
  const fixture = await installUserConsole(page, { admin: {} });
  await page.goto("./");
  await enterUserMode(page);
  const role = modeBar(page).getByRole("combobox", { name: "미리 볼 역할" });
  await expect(role.getByRole("option")).toHaveText(["개발자", "팀 운영자", "감사 담당"]);
  await role.selectOption("team_manager");
  await expect(sidebar(page).getByRole("link", { name: "플레이그라운드", exact: true })).toHaveCount(0);
  await expect(sidebar(page).getByRole("link", { name: "API 키", exact: true })).toHaveCount(0);
  await expect(sidebar(page).getByRole("link", { name: "사용량", exact: true })).toBeVisible();
  expect(fixture.previewRequests).toContain("team_manager");
  fixture.check();
});

test("사용자 모드에서 관리자 화면 주소를 열면 안내 화면이 나온다", async ({ page }) => {
  const fixture = await installUserConsole(page, { admin: {} });
  await page.goto("./");
  await enterUserMode(page);
  await page.goto("system/settings");
  const gate = page.getByRole("alert");
  await expect(gate.getByRole("heading", { name: "사용자 모드에서는 볼 수 없는 화면입니다" })).toBeVisible();
  await expect(gate).toContainText("개발자 역할의 사용자는 이 화면을 열 수 없습니다");
  expect(await violations(page)).toEqual([]);
  await gate.getByRole("button", { name: "관리자 모드로 전환" }).click();
  await expect(modeBar(page)).toHaveCount(0);
  await expect(page).toHaveURL(/\/app\/system\/settings$/u);
  await expect(page.getByRole("heading", { name: "사용자 모드에서는 볼 수 없는 화면입니다" })).toHaveCount(0);
  await expect(sidebar(page)).not.toHaveClass(/console-sidebar/u);
  fixture.check();
});

test("새로고침해도 사용자 모드와 역할이 유지된다", async ({ page }) => {
  const fixture = await installUserConsole(page, { admin: {} });
  await page.goto("./");
  await enterUserMode(page);
  await expect(page).toHaveURL(/\/app\/console$/u);
  await modeBar(page).getByRole("combobox", { name: "미리 볼 역할" }).selectOption("auditor");
  await expect(page.getByRole("heading", { level: 1 })).toContainText("환영합니다");
  await page.reload();
  await expect(modeBar(page)).toBeVisible();
  await expect(modeBar(page).getByRole("combobox", { name: "미리 볼 역할" })).toHaveValue("auditor");
  await expect(sidebar(page)).toHaveClass(/console-sidebar/u);
  await page.goto("./");
  await expect(page).toHaveURL(/\/app\/console$/u);
  fixture.check();
});

test("모드 띠는 키보드로 쓸 수 있고, 명령 팔레트에서도 전환한다", async ({ page }) => {
  const fixture = await installUserConsole(page, { admin: {} });
  await page.goto("./");
  await expect(page.getByRole("button", { name: "사용자 모드로 보기" })).toBeVisible();
  await page.keyboard.press("Control+k");
  await page.getByRole("combobox", { name: "메뉴 검색" }).fill("사용자 모드");
  await page.getByRole("option", { name: /사용자 모드로 보기/u }).click();
  await expect(modeBar(page)).toBeVisible();
  await modeBar(page).getByRole("combobox", { name: "미리 볼 역할" }).focus();
  await page.keyboard.press("Tab");
  await expect(modeBar(page).locator("summary")).toBeFocused();
  await page.keyboard.press("Tab");
  const exit = modeBar(page).getByRole("button", { name: "관리자 모드로 돌아가기" });
  await expect(exit).toBeFocused();
  await page.keyboard.press("Enter");
  await expect(modeBar(page)).toHaveCount(0);
  fixture.check();
});

test("390px에서 모드 띠가 한 줄에 들어가고 가로 넘침이 없다", async ({ page }) => {
  const fixture = await installUserConsole(page, { admin: {} });
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto("./");
  await enterUserMode(page);
  await expect(page.getByRole("heading", { level: 1 })).toContainText("환영합니다");
  const bar = modeBar(page);
  await expect(bar.getByRole("combobox", { name: "미리 볼 역할" })).toBeVisible();
  await expect(bar.getByRole("button", { name: "관리자 모드" })).toBeVisible();
  expect((await bar.boundingBox())?.height).toBeLessThan(50);
  expect(await overflow(page)).toBeLessThanOrEqual(0);
  // The drawer is the user console's.
  await page.getByRole("button", { name: "탐색 메뉴 열기" }).click();
  const drawer = page.getByRole("dialog", { name: "주 메뉴" });
  await expect(drawer.getByRole("link", { name: "사용량", exact: true })).toBeVisible();
  await page.keyboard.press("Escape");
  expect(await violations(page)).toEqual([]);
  await page.goto("system/settings");
  await expect(page.getByRole("heading", { name: "사용자 모드에서는 볼 수 없는 화면입니다" })).toBeVisible();
  expect(await overflow(page)).toBeLessThanOrEqual(0);
  fixture.check();
});

test("어두운 테마와 영어에서도 모드 띠를 읽을 수 있다", async ({ page }) => {
  const fixture = await installUserConsole(page, { admin: {} });
  await page.emulateMedia({ colorScheme: "dark" });
  await page.goto("./");
  await enterUserMode(page);
  await sidebar(page).getByRole("group", { name: "언어" }).getByRole("button", { name: "English" }).click();
  const bar = page.getByRole("region", { name: "User mode" });
  await expect(bar).toContainText("Viewing as a user");
  await expect(bar.getByRole("combobox", { name: "Role to preview" })).toContainText("Developer");
  await expect(page.getByRole("heading", { level: 1 })).toBeVisible();
  expect(await violations(page)).toEqual([]);
  fixture.check();
});

test("역할 미리보기를 모르는 서버에서는 관리자 화면만 뺀 메뉴를 보여 준다", async ({ page }) => {
  const fixture = await installUserConsole(page, { admin: { previewSupported: false } });
  await page.goto("./");
  await enterUserMode(page);
  await expect(modeBar(page)).toContainText("역할 미리보기는 v0.86.188부터");
  await expect(modeBar(page).getByRole("combobox", { name: "미리 볼 역할" })).toBeDisabled();
  await expect(sidebar(page)).toHaveClass(/console-sidebar/u);
  await page.goto("overview");
  await expect(page.getByRole("heading", { name: "사용자 모드에서는 볼 수 없는 화면입니다" })).toBeVisible();
  fixture.check();
});

test("관리자 권한이 없는 사용자에게는 모드 전환이 없다", async ({ page }) => {
  const fixture = await installUserConsole(page);
  await page.goto("console");
  await expect(page.getByRole("heading", { level: 1 })).toContainText("환영합니다");
  await expect(page.getByRole("button", { name: "사용자 모드로 보기" })).toHaveCount(0);
  await expect(modeBar(page)).toHaveCount(0);
  expect(fixture.previewRequests).toEqual([]);
  fixture.check();
});
