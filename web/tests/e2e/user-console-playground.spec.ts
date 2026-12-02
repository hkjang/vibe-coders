import { expect, test, type Page } from "@playwright/test";
import type axe from "axe-core";
import { installConsolePages } from "../fixtures/user-console-support-browser";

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

const noOverflow = (page: Page) =>
  page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth + 1);

test("메시지를 보내면 스트림 답변과 지표, 로그 링크가 보인다", async ({ page }) => {
  const fixture = await installConsolePages(page);
  await page.goto("console/playground");
  await expect(page.getByRole("heading", { name: "무엇이든 물어보세요." })).toBeVisible();
  await expect(page.getByLabel("모델", { exact: true })).toHaveValue("public-balanced");

  const box = page.getByRole("textbox", { name: "메시지", exact: true });
  await box.fill("안녕하세요");
  await box.press("Shift+Enter");
  await box.pressSequentially("둘째 줄");
  await expect(box).toHaveValue("안녕하세요\n둘째 줄");
  await box.press("Enter");

  const log = page.getByRole("log", { name: "대화 내용" });
  await expect(log).toContainText("안녕하세요! 무엇을 도와드릴까요?");
  await expect(log).toContainText("입력 12 · 출력 7");
  await expect(log).toContainText("응답 시간");
  await expect(box).toHaveValue("");
  await expect(page.getByRole("link", { name: "로그에서 보기" })).toHaveAttribute(
    "href",
    "/app/console/logs?q=trace_playground_1",
  );

  // The exact request the backend is checked against.
  expect(fixture.streams).toHaveLength(1);
  expect(fixture.streams[0]?.body).toEqual({
    model: "public-balanced",
    messages: [{ role: "user", content: "안녕하세요\n둘째 줄" }],
    temperature: 0.7,
    top_p: 1,
    max_tokens: 1024,
  });
  expect(fixture.streams[0]?.headers).toMatchObject({
    accept: "text/event-stream",
    "content-type": "application/json",
    "x-vibe-ui": "app",
    "x-vibe-route": "my.playground",
  });

  // Model and key choices live in the address and survive a reload; the chat does not.
  await page.getByLabel("모델", { exact: true }).selectOption("public-fast");
  await page.getByRole("combobox", { name: "API 키", exact: true }).selectOption("public-key-2");
  await expect(page).toHaveURL(/model=public-fast/u);
  await expect(page).toHaveURL(/api_key_id=public-key-2/u);
  await page.getByLabel("시스템 프롬프트").fill("짧게 답하세요.");
  await box.fill("다시");
  await box.press("Enter");
  await expect.poll(() => fixture.streams.length).toBe(2);
  expect(fixture.streams[1]?.body).toMatchObject({
    model: "public-fast",
    key_id: "public-key-2",
    system: "짧게 답하세요.",
    messages: [
      { role: "user", content: "안녕하세요\n둘째 줄" },
      { role: "assistant", content: "안녕하세요! 무엇을 도와드릴까요?" },
      { role: "user", content: "다시" },
    ],
  });
  expect(await page.evaluate(() => JSON.stringify([localStorage, sessionStorage]))).not.toContain("둘째 줄");
  await page.reload();
  await expect(page.getByLabel("모델", { exact: true })).toHaveValue("public-fast");
  await expect(page.getByRole("combobox", { name: "API 키", exact: true })).toHaveValue("public-key-2");
  await expect(page.getByRole("heading", { name: "무엇이든 물어보세요." })).toBeVisible();
  fixture.check();
});

test("답변을 중지하고, 다시 생성하고, 확인 뒤 대화를 지운다", async ({ page }) => {
  const fixture = await installConsolePages(page);
  fixture.state.stream.mode = "hang";
  await page.goto("console/playground");
  const box = page.getByRole("textbox", { name: "메시지", exact: true });
  await box.fill("오래 걸리는 질문");
  await box.press("Enter");
  const stop = page.getByRole("button", { name: "답변 중지" });
  await expect(stop).toBeVisible();
  // The next message can be drafted while the answer is still coming.
  await box.fill("다음 질문 초안");
  await stop.click();
  await expect(page.getByText("중지됨")).toBeVisible();
  await expect(page.getByRole("button", { name: "보내기" })).toBeEnabled();
  await expect(box).toHaveValue("다음 질문 초안");
  await fixture.release();

  fixture.state.stream.mode = "ok";
  await box.fill("");
  await page.getByRole("button", { name: "답변 다시 생성" }).click();
  await expect(page.getByRole("log", { name: "대화 내용" })).toContainText("무엇을 도와드릴까요?");
  expect(fixture.streams.at(-1)?.body.messages).toEqual([{ role: "user", content: "오래 걸리는 질문" }]);

  await page.getByRole("button", { name: "대화 지우기" }).click();
  const dialog = page.getByRole("dialog", { name: "대화를 지울까요?" });
  await dialog.getByRole("button", { name: "취소" }).click();
  await expect(page.getByText("오래 걸리는 질문")).toBeVisible();
  await expect(page.getByRole("button", { name: "대화 지우기" })).toBeFocused();
  await page.getByRole("button", { name: "대화 지우기" }).click();
  await dialog.getByRole("button", { name: "지우기" }).click();
  await expect(page.getByRole("heading", { name: "무엇이든 물어보세요." })).toBeVisible();
  await expect(page.getByRole("button", { name: "대화 지우기" })).toBeDisabled();
  await expect(box).toBeFocused();
  fixture.check();
});

test("키가 없으면 안내하고 API 키 화면으로 보낸다", async ({ page }) => {
  const fixture = await installConsolePages(page);
  fixture.state.canChat = false;
  fixture.state.blockReason = "no_key";
  await page.goto("console/playground");
  await expect(page.getByRole("heading", { name: "API 키가 필요합니다." })).toBeVisible();
  await expect(page.getByRole("textbox", { name: "메시지", exact: true })).toBeDisabled();
  expect(fixture.streams).toHaveLength(0);
  await page.getByRole("link", { name: "API 키로 이동" }).click();
  await expect(page.getByRole("heading", { level: 1, name: "API 키" })).toBeVisible();
  await expect(page.getByRole("heading", { name: "내 API 키" })).toBeVisible();
  await expect(page.getByRole("region", { name: "curl 예제" })).toContainText(
    "curl https://gateway.example/v1/chat/completions",
  );
  await expect(page.getByRole("button", { name: "키 발급" })).toBeEnabled();
  fixture.check();
});

test("보내는 순간 키가 사라졌거나 한도에 걸려도 대화는 남는다", async ({ page }) => {
  const fixture = await installConsolePages(page);
  fixture.state.stream.mode = "rate_limited";
  await page.goto("console/playground");
  const box = page.getByRole("textbox", { name: "메시지", exact: true });
  await box.fill("첫 질문");
  await box.press("Enter");
  await expect(page.getByText("요청이 너무 많습니다.")).toBeVisible();
  await expect(page.getByText("12초 뒤에 다시 시도하세요.")).toBeVisible();
  await expect(page.getByText("첫 질문")).toBeVisible();

  fixture.state.stream.mode = "no_key";
  fixture.state.canChat = false;
  fixture.state.blockReason = "no_key";
  await page.getByRole("button", { name: "다시 시도" }).click();
  await expect(page.getByText("사용할 수 있는 API 키가 없습니다.")).toBeVisible();
  await expect(page.getByRole("heading", { name: "API 키가 필요합니다." })).toBeVisible();
  await expect(page.getByText("첫 질문")).toBeVisible();
  await expect(box).toBeDisabled();
  fixture.check();
});

test("영어로 전환하면 플레이그라운드가 영어로 보인다", async ({ page }) => {
  const fixture = await installConsolePages(page, { language: "en" });
  fixture.state.stream.tokens = ["Hello! ", "How can I help?"];
  await page.goto("console/playground");
  await expect(page.getByRole("heading", { level: 1, name: "Playground" })).toBeVisible();
  const box = page.getByRole("textbox", { name: "Message", exact: true });
  await box.fill("Hi");
  await box.press("Enter");
  await expect(page.getByRole("log", { name: "Messages" })).toContainText("Hello! How can I help?");
  await expect(page.getByRole("log", { name: "Messages" })).toContainText("12 in · 7 out");
  await expect(page.getByRole("link", { name: "View in logs" })).toBeVisible();
  await expect(page.getByRole("button", { name: "Regenerate answer" })).toBeVisible();
  fixture.check();
});

for (const theme of ["light", "dark"] as const) {
  for (const viewport of [
    { width: 1280, height: 800 },
    { width: 390, height: 844 },
  ]) {
    test(`플레이그라운드 접근성과 배치 ${theme} ${viewport.width}`, async ({ page }, info) => {
      await page.setViewportSize(viewport);
      await page.emulateMedia({ colorScheme: theme, reducedMotion: "reduce" });
      const fixture = await installConsolePages(page);
      fixture.state.stream.tokens = [
        "예제입니다.\n\n```python\nfor i in range(3):\n    print('아주 긴 줄입니다 ' * 12, i)\n```\n",
        "필요하면 더 물어보세요.",
      ];
      await page.goto("console/playground");
      await expect(page.getByRole("heading", { name: "무엇이든 물어보세요." })).toBeVisible();
      await expect.poll(() => violations(page)).toEqual([]);
      expect(await noOverflow(page)).toBe(true);
      await page.screenshot({ path: info.outputPath("playground-empty.png") });

      const box = page.getByRole("textbox", { name: "메시지", exact: true });
      await box.fill("파이썬 반복문 예제를 보여 주세요. " + "길게 ".repeat(30));
      await box.press("Enter");
      await expect(page.getByRole("region", { name: "코드 블록" })).toContainText("for i in range(3):");
      await expect(page.getByText("필요하면 더 물어보세요.")).toBeVisible();
      await expect.poll(() => violations(page)).toEqual([]);
      expect(await noOverflow(page)).toBe(true);
      await expect(box).toBeInViewport();
      await page.screenshot({ path: info.outputPath("playground-chat.png") });

      const settings = page.getByRole("button", { name: "설정", exact: true });
      if (viewport.width < 1024) {
        // On a phone the settings are a bottom sheet.
        await expect(page.getByLabel("모델", { exact: true })).toHaveCount(0);
        await settings.click();
        const sheet = page.getByRole("dialog", { name: "대화 설정" });
        await expect(sheet.getByLabel("모델", { exact: true })).toHaveValue("public-balanced");
        await expect.poll(() => violations(page)).toEqual([]);
        expect(await noOverflow(page)).toBe(true);
        await page.screenshot({ path: info.outputPath("playground-settings.png") });
        await page.keyboard.press("Escape");
        await expect(settings).toBeFocused();
      } else {
        await expect(page.getByRole("complementary", { name: "대화 설정" })).toBeVisible();
        await settings.click();
        await expect(page.getByRole("complementary", { name: "대화 설정" })).toHaveCount(0);
        await expect(settings).toHaveAttribute("aria-expanded", "false");
        await settings.click();
        await expect(page.getByRole("complementary", { name: "대화 설정" })).toBeVisible();
      }
      fixture.check();
    });
  }
}

test("360 px 에서도 가로로 넘치지 않는다", async ({ page }) => {
  await page.setViewportSize({ width: 360, height: 740 });
  const fixture = await installConsolePages(page);
  await page.goto("console/playground");
  const box = page.getByRole("textbox", { name: "메시지", exact: true });
  await box.fill("https://example.invalid/" + "a".repeat(180));
  await box.press("Enter");
  await expect(page.getByRole("log", { name: "대화 내용" })).toContainText("무엇을 도와드릴까요?");
  expect(await noOverflow(page)).toBe(true);
  fixture.check();
});
