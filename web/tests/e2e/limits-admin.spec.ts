import { expect, test, type Page } from "@playwright/test";
import type axe from "axe-core";
import { installLimitsAdmin } from "../fixtures/limits-admin-browser";

// Install the audit before navigation so the production CSP stays in force.
test.beforeEach(async ({ page }) => {
  await page.addInitScript({ path: "node_modules/axe-core/axe.min.js" });
});

async function violations(page: Page) {
  return page.evaluate(async () => {
    // Let finite transitions settle so colours are read at rest, but never wait forever:
    // a transition on an element that is not painted can stay pending and never settle.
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

const noOverflow = (page: Page) =>
  page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth + 1);

test("사용자의 월간 금액 한도와 RPM을 바꾸면 목록에 반영된다", async ({ page }) => {
  const fixture = await installLimitsAdmin(page);
  await page.goto("finops/limits");
  const table = page.getByRole("table", { name: "사용자별 한도" });
  const lee = table.getByRole("row").filter({ hasText: "lee@example.invalid" });
  await expect(lee).toContainText("한도 없음");
  await lee.getByRole("button", { name: "lee@example.invalid 한도 열기" }).click();
  await expect(page).toHaveURL(/item=user-lee/u);

  const sheet = page.getByRole("dialog", { name: /사용자 한도 · lee@example.invalid/u });
  await sheet.getByRole("group", { name: "월간 한도" }).getByLabel("금액 (원)").fill("30000");
  await sheet
    .getByRole("group", { name: "RPM 설정 방식" })
    .getByRole("button", { name: "값", exact: true })
    .click();
  await sheet.getByLabel("RPM 값").fill("20");
  await sheet.getByRole("button", { name: "저장" }).click();
  await expect(page.getByText("한도를 저장했습니다.")).toBeVisible();
  expect(fixture.writes).toEqual([
    {
      method: "PUT",
      path: "/admin/limits/users/user-lee",
      body: {
        revision: "rev-1",
        monthly: { limit_tokens: 0, limit_krw: 30000 },
        rpm: { mode: "value", value: 20 },
        note: "",
      },
    },
  ]);
  await sheet.getByRole("button", { name: "닫기", exact: true }).click();
  await expect(sheet).toBeHidden();
  await expect(lee.getByRole("meter", { name: "사용자 월간 한도" })).toHaveAttribute("aria-valuenow", "7");
  await expect(lee).toContainText("RPM 20");
  fixture.check();
});

test("키 두 개를 골라 미리보기로 전후를 본 뒤 일괄 적용한다", async ({ page }) => {
  const fixture = await installLimitsAdmin(page);
  await page.goto("finops/limits?tab=keys");
  const table = page.getByRole("table", { name: "키별 한도" });
  await table.getByRole("checkbox", { name: "노트북 선택" }).check();
  await table.getByRole("checkbox", { name: "CI 파이프라인 선택" }).check();
  await expect(page.getByText("2개 선택됨")).toBeVisible();
  await page.getByRole("button", { name: "일괄 변경" }).click();

  const dialog = page.getByRole("dialog", { name: "2개 키 한도 일괄 변경" });
  await dialog.getByRole("checkbox", { name: "요청당 상한 바꾸기" }).check();
  await dialog.getByLabel("요청 1건의 예상 비용 상한 (원)").fill("300");
  await dialog.getByRole("checkbox", { name: "TPM 바꾸기" }).check();
  await dialog
    .getByRole("group", { name: "TPM 설정 방식" })
    .getByRole("button", { name: "값", exact: true })
    .click();
  await dialog.getByLabel("TPM 값").fill("40000");
  await dialog.getByRole("button", { name: "미리보기" }).click();
  const preview = dialog.getByRole("table", { name: "대상별 변경 전후" });
  await expect(preview.getByRole("row").filter({ hasText: "노트북" })).toContainText("기본값 따름 → 40,000");
  await expect(preview.getByRole("row").filter({ hasText: "CI 파이프라인" })).toContainText("없음 → ₩300");
  expect(fixture.writes).toHaveLength(1);
  await dialog.getByRole("button", { name: "2개에 적용" }).click();
  await expect(dialog).toBeHidden();
  await expect(page.getByText("2개 대상에 적용했습니다.")).toBeVisible();
  expect(fixture.writes.map((write) => (write.body as { dry_run: boolean }).dry_run)).toEqual([true, false]);
  expect(fixture.keys.map((key) => key.own.budget_limit_krw)).toEqual([300, 300, 500]);
  await expect(table.getByRole("row").filter({ hasText: "노트북" })).toContainText("₩300");
  fixture.check();
});

test("읽기 전용 관리자는 모든 변경이 꺼져 있다", async ({ page }) => {
  const fixture = await installLimitsAdmin(page, { readonly: true });
  await page.goto("finops/limits?item=user-kim");
  await expect(page.getByText(/한도를 변경하려면 admin:write 권한이 필요합니다/u).first()).toBeVisible();
  const sheet = page.getByRole("dialog", { name: /사용자 한도 · kim@example.invalid/u });
  await expect(sheet.getByRole("group", { name: "월간 한도" }).getByLabel("금액 (원)")).toBeDisabled();
  await expect(sheet.getByRole("button", { name: "저장" })).toBeDisabled();
  await sheet.getByRole("button", { name: "닫기", exact: true }).click();
  await page
    .getByRole("table", { name: "사용자별 한도" })
    .getByRole("checkbox", { name: "kim@example.invalid 선택" })
    .check();
  await expect(page.getByRole("button", { name: "일괄 변경" })).toBeDisabled();
  await page.getByRole("tab", { name: "기본값" }).click();
  await expect(page.getByLabel("키마다 RPM")).toBeDisabled();
  expect(fixture.writes).toEqual([]);
  fixture.check();
});

for (const theme of ["light", "dark"] as const) {
  for (const width of [1280, 390] as const) {
    test(`한도 관리 접근성과 배치 ${theme} ${width}`, async ({ page }, info) => {
      test.slow();
      await page.setViewportSize({ width, height: width === 390 ? 844 : 800 });
      await page.emulateMedia({ colorScheme: theme, reducedMotion: "reduce" });
      const fixture = await installLimitsAdmin(page);
      await page.goto("finops/limits");
      await expect(page.getByRole("table", { name: "사용자별 한도" })).toContainText("kim@example.invalid");
      await expect.poll(() => violations(page)).toEqual([]);
      expect(await noOverflow(page)).toBe(true);
      await page.screenshot({ path: info.outputPath("users.png"), fullPage: true });

      await page.goto("finops/limits?item=user-kim");
      const sheet = page.getByRole("dialog", { name: /사용자 한도 · kim@example.invalid/u });
      await expect(sheet.getByRole("group", { name: "월간 한도" })).toBeVisible();
      await expect.poll(() => violations(page)).toEqual([]);
      await page.screenshot({ path: info.outputPath("user-detail.png") });
      await sheet.getByRole("button", { name: "닫기", exact: true }).click();

      await page.goto("finops/limits?tab=keys");
      await expect(page.getByRole("table", { name: "키별 한도" })).toContainText("CI 파이프라인");
      await expect.poll(() => violations(page)).toEqual([]);
      expect(await noOverflow(page)).toBe(true);
      await page.screenshot({ path: info.outputPath("keys.png"), fullPage: true });

      await page.goto("finops/limits?tab=defaults");
      await expect(page.getByText(/자기 속도 제한 설정 없이/u)).toBeVisible();
      await expect.poll(() => violations(page)).toEqual([]);
      expect(await noOverflow(page)).toBe(true);
      await page.screenshot({ path: info.outputPath("defaults.png"), fullPage: true });
      fixture.check();
    });
  }
}
