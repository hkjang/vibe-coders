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

test("공지를 열면 읽음으로 표시되고 상단 띠도 사라진다", async ({ page }) => {
  const fixture = await installConsolePages(page);
  await page.goto("console/notices");
  const band = page.getByRole("status", { name: "고정 공지" });
  await expect(band).toContainText("12월 5일 02시 정기 점검");
  await expect(page.getByText("읽지 않음 1")).toBeVisible();
  const list = page.getByRole("navigation", { name: "공지 목록" });
  await expect(list.getByRole("img", { name: "읽지 않음" })).toHaveCount(1);

  await list.getByRole("button", { name: /12월 5일 02시 정기 점검/u }).click();
  await expect(page).toHaveURL(/notice=notice-pinned/u);
  const detail = page.getByRole("region", { name: "공지 내용" });
  await expect(detail.getByRole("heading", { name: "12월 5일 02시 정기 점검" })).toBeVisible();
  await expect(detail).toContainText("긴급한 작업은 점검 전에 마쳐 주세요.");
  await expect
    .poll(() => fixture.writes.map((write) => write.path))
    .toEqual(["/me/notices/notice-pinned/read"]);
  await expect(band).toHaveCount(0);
  await expect(page.getByText("읽지 않음 1")).toHaveCount(0);
  await expect(list.getByRole("img", { name: "읽지 않음" })).toHaveCount(0);

  await page.reload();
  await expect(detail.getByRole("heading", { name: "12월 5일 02시 정기 점검" })).toBeVisible();
  await expect(band).toHaveCount(0);
  expect(fixture.writes).toHaveLength(1);
  fixture.check();
});

test("상단 띠의 링크로 공지를 열거나, 닫아서 읽음으로 표시한다", async ({ page }) => {
  const fixture = await installConsolePages(page);
  await page.goto("console/docs");
  const band = page.getByRole("status", { name: "고정 공지" });
  await expect(band).toContainText("12월 5일 02시 정기 점검");
  await expect(band.getByRole("link", { name: "공지 보기" })).toHaveAttribute(
    "href",
    "/app/console/notices?notice=notice-pinned",
  );
  await band.getByRole("button", { name: "공지 닫기 (읽음으로 표시)" }).click();
  await expect(band).toHaveCount(0);
  await expect
    .poll(() => fixture.writes.map((write) => write.path))
    .toEqual(["/me/notices/notice-pinned/read"]);
  await page.reload();
  await expect(page.getByRole("heading", { level: 1, name: "문서" })).toBeVisible();
  await expect(band).toHaveCount(0);
  fixture.check();
});

test("피드백을 보내면 내역에 보인다", async ({ page }) => {
  const fixture = await installConsolePages(page);
  await page.goto("console/feedback");
  await page.getByLabel("분류").selectOption("feature");
  await page.getByRole("radio", { name: "4점" }).check({ force: true });
  const message = page.getByRole("textbox", { name: "내용" });
  await message.fill("모델을 나란히 비교하는 화면이 있으면 좋겠습니다.");
  await expect(page.getByText("27 / 4,000")).toBeVisible();
  await page.getByRole("button", { name: "의견 보내기" }).click();

  await expect(page.getByRole("tab", { name: "내역" })).toHaveAttribute("aria-selected", "true");
  await expect(page).toHaveURL(/tab=history/u);
  const history = page.getByRole("list", { name: "내 의견" });
  await expect(history).toContainText("모델을 나란히 비교하는 화면이 있으면 좋겠습니다.");
  await expect(history).toContainText("기능 제안");
  await expect(history).toContainText("접수");
  await expect(history).toContainText("4/5");
  expect(fixture.writes).toEqual([
    {
      method: "POST",
      path: "/me/feedback",
      body: {
        kind: "feedback",
        category: "feature",
        message: "모델을 나란히 비교하는 화면이 있으면 좋겠습니다.",
        rating: 4,
      },
    },
  ]);
  // Inquiries are not mixed into the feedback history.
  await expect(history).not.toContainText("키가 401 을 받습니다");
  fixture.check();
});

test("문의는 키처럼 보이는 값을 막고, 보내면 내역에서 진행 상태를 본다", async ({ page }) => {
  const fixture = await installConsolePages(page);
  await page.goto("console/contact");
  await expect(page.getByText("API 키, 비밀번호, 개인정보를 붙여 넣지 마세요.")).toBeVisible();
  await page.getByLabel("분류").selectOption("error");
  await page.getByRole("textbox", { name: "제목" }).fill("요청이 502 로 끝납니다");
  const message = page.getByRole("textbox", { name: "내용" });
  await message.fill("헤더: Authorization: Bearer corp_abcdefghijklmnopqrstuvwxyz0123456789ABCD");
  await expect(page.getByText(/API 키나 토큰처럼 보이는 값이 있습니다/u)).toBeVisible();
  await expect(page.getByRole("button", { name: "문의 보내기" })).toBeDisabled();
  expect(fixture.writes).toHaveLength(0);

  await message.fill("요청 ID trace_abc 가 502 로 끝났습니다.");
  await page.getByRole("button", { name: "문의 보내기" }).click();
  const history = page.getByRole("list", { name: "내 문의" });
  await expect(history.getByRole("heading", { name: "요청이 502 로 끝납니다" })).toBeVisible();
  await expect(history.getByRole("heading", { name: "키가 401 을 받습니다" })).toBeVisible();
  await expect(page.getByText("내 문의 2건")).toBeVisible();
  expect(fixture.writes[0]?.body).toMatchObject({
    kind: "inquiry",
    category: "error",
    subject: "요청이 502 로 끝납니다",
    message: "요청 ID trace_abc 가 502 로 끝났습니다.",
  });
  fixture.check();
});

test("너무 자주 보내면 잠시 후 다시 보내라고 알리고 글은 남는다", async ({ page }) => {
  const fixture = await installConsolePages(page);
  fixture.state.feedbackStatus = 429;
  await page.goto("console/feedback");
  await page.getByRole("textbox", { name: "내용" }).fill("또 보냅니다");
  await page.getByRole("button", { name: "의견 보내기" }).click();
  await expect(page.getByText(/잠시 후 다시 보내 주세요/u)).toBeVisible();
  await expect(page.getByRole("textbox", { name: "내용" })).toHaveValue("또 보냅니다");
  await expect(page.getByRole("tab", { name: "작성" })).toHaveAttribute("aria-selected", "true");
  fixture.check();
});

test("문서 화면은 이 게이트웨이 주소로 예제를 만든다", async ({ page }) => {
  const fixture = await installConsolePages(page);
  await page.goto("console/docs");
  await expect(page.getByText("https://gateway.example/v1", { exact: true })).toBeVisible();
  await expect(page.getByRole("region", { name: "curl 예제" })).toContainText(
    "curl https://gateway.example/v1/chat/completions",
  );
  await page.getByRole("tab", { name: "Python" }).click();
  await expect(page.getByRole("region", { name: "Python 예제" })).toContainText(
    'base_url="https://gateway.example/v1"',
  );
  await expect(page.getByRole("link", { name: /API 문서 \(Swagger\)/u })).toHaveAttribute("href", "/swagger");
  await expect(page.getByRole("link", { name: /사용자 가이드/u })).toHaveAttribute("target", "_blank");
  await expect(page.getByText("외부 사이트")).toBeVisible();
  fixture.check();
});

test("관리자가 공지를 작성하고 문의에 답변한다", async ({ page }) => {
  const fixture = await installConsolePages(page, { admin: true });
  await page.goto("system/support");
  const notices = page.getByRole("table", { name: "공지 목록" });
  await expect(notices).toContainText("12월 5일 02시 정기 점검");

  await page.getByRole("button", { name: "공지 작성" }).click();
  const editor = page.getByRole("dialog", { name: "공지 작성" });
  await editor.getByLabel("제목").fill("요금표 변경 안내");
  await editor.getByLabel("내용").fill("1월 1일부터 public-fast 단가가 바뀝니다.");
  await editor.getByLabel("등급").selectOption("critical");
  await editor.getByRole("switch", { name: "상단 고정 (띠로 표시)" }).click();
  await editor.getByLabel("링크 주소").fill("/app/console/cost");
  await editor.getByLabel("게시 시작 (한국 시간)").fill("2030-01-05T09:00");
  await editor.getByRole("checkbox", { name: /개발자/u }).check();
  const preview = editor.getByRole("group", { name: "띠 미리보기" });
  await expect(preview).toContainText("요금표 변경 안내");
  await expect(preview).toContainText("긴급");
  await editor.getByRole("button", { name: "공지 등록" }).click();
  await expect(editor).toBeHidden();
  await expect(notices).toContainText("요금표 변경 안내");
  expect(fixture.writes[0]).toEqual({
    method: "POST",
    path: "/admin/notices",
    body: {
      title: "요금표 변경 안내",
      body: "1월 1일부터 public-fast 단가가 바뀝니다.",
      level: "critical",
      pinned: true,
      link_url: "/app/console/cost",
      link_label: "",
      starts_at: "2030-01-05T09:00:00+09:00",
      ends_at: "",
      audience_roles: ["developer"],
      enabled: true,
    },
  });

  await page.getByRole("tab", { name: "피드백·문의" }).click();
  await expect(page).toHaveURL(/tab=feedback/u);
  await page.getByLabel("종류").selectOption("inquiry");
  await expect(page).toHaveURL(/kind=inquiry/u);
  const table = page.getByRole("table", { name: "피드백·문의 목록" });
  await expect(table).toContainText("person@example.invalid");
  await table.getByRole("button", { name: /키가 401 을 받습니다 열기/u }).click();
  await expect(page).toHaveURL(/item=inquiry-1/u);
  const sheet = page.getByRole("dialog", { name: "키가 401 을 받습니다" });
  await expect(sheet).toContainText("어제부터 노트북 키로 401 이 납니다.");
  await sheet.getByLabel("답변").fill("키가 만료되었습니다. 새 키를 발급해 주세요.");
  await expect(sheet.getByLabel("상태")).toHaveValue("answered");
  await sheet.getByRole("button", { name: "답변·상태 저장" }).click();
  await expect(sheet).toBeHidden();
  await expect(table).toContainText("답변 완료");
  expect(fixture.writes[1]).toEqual({
    method: "PATCH",
    path: "/admin/feedback/inquiry-1",
    body: { status: "answered", reply: "키가 만료되었습니다. 새 키를 발급해 주세요." },
  });

  // Deleting a notice asks first.
  await page.getByRole("tab", { name: "공지", exact: true }).click();
  await page.getByRole("button", { name: "요금표 변경 안내 삭제" }).click();
  const confirm = page.getByRole("dialog", { name: "공지를 삭제할까요?" });
  await confirm.getByRole("button", { name: "삭제" }).click();
  await expect(confirm).toBeHidden();
  await expect(notices).not.toContainText("요금표 변경 안내");
  fixture.check();
});

test("영어로 전환하면 사용자 화면이 영어로 보인다", async ({ page }) => {
  const fixture = await installConsolePages(page, { language: "en" });
  await page.goto("console/notices?notice=notice-model");
  await expect(page.getByRole("heading", { level: 1, name: "Notices" })).toBeVisible();
  await expect(page.getByRole("status", { name: "Pinned notice" })).toContainText("Warning");
  await expect(page.getByText("1 unread")).toBeVisible();
  await page.goto("console/contact");
  await expect(page.getByRole("heading", { level: 1, name: "Contact" })).toBeVisible();
  await expect(page.getByText("Do not paste API keys, passwords or personal data.")).toBeVisible();
  await page.getByRole("tab", { name: "History" }).click();
  await expect(page.getByRole("list", { name: "My inquiries" })).toContainText("Received");
  await page.goto("console/docs");
  await expect(page.getByRole("heading", { name: "Quick start" })).toBeVisible();
  await expect(page.getByRole("table", { name: "Error codes" })).toBeVisible();
  fixture.check();
});

const userScreens: ReadonlyArray<{ name: string; path: string; ready: (page: Page) => Promise<void> }> = [
  {
    name: "notices",
    path: "console/notices?notice=notice-model",
    ready: async (page) => {
      await expect(
        page
          .getByRole("region", { name: "공지 내용" })
          .getByRole("heading", { name: "새 모델 public-fast 추가" }),
      ).toBeVisible();
    },
  },
  {
    name: "feedback",
    path: "console/feedback",
    ready: async (page) => {
      await expect(page.getByRole("button", { name: "의견 보내기" })).toBeVisible();
    },
  },
  {
    name: "contact-history",
    path: "console/contact?tab=history",
    ready: async (page) => {
      await expect(page.getByRole("list", { name: "내 문의" })).toContainText("키가 401 을 받습니다");
    },
  },
  {
    name: "docs",
    path: "console/docs",
    ready: async (page) => {
      await expect(page.getByRole("region", { name: "curl 예제" })).toContainText("gateway.example");
    },
  },
  {
    name: "keys",
    path: "console/keys",
    ready: async (page) => {
      await expect(page.getByRole("heading", { name: "키 사용법" })).toBeVisible();
      await expect(page.getByRole("region", { name: "curl 예제" })).toContainText("gateway.example");
    },
  },
];

for (const theme of ["light", "dark"] as const) {
  for (const width of [1280, 390] as const) {
    test(`사용자 화면 접근성과 배치 ${theme} ${width}`, async ({ page }, info) => {
      test.slow();
      await page.setViewportSize({ width, height: width === 390 ? 844 : 800 });
      await page.emulateMedia({ colorScheme: theme, reducedMotion: "reduce" });
      const fixture = await installConsolePages(page);
      for (const screen of userScreens) {
        await page.goto(screen.path);
        await screen.ready(page);
        await expect.poll(() => violations(page), { message: screen.name }).toEqual([]);
        expect(await noOverflow(page), screen.name).toBe(true);
        await page.screenshot({ path: info.outputPath(`${screen.name}.png`), fullPage: true });
      }
      fixture.check();
    });

    test(`공지·문의 관리 접근성과 배치 ${theme} ${width}`, async ({ page }, info) => {
      await page.setViewportSize({ width, height: width === 390 ? 844 : 800 });
      await page.emulateMedia({ colorScheme: theme, reducedMotion: "reduce" });
      const fixture = await installConsolePages(page, { admin: true });
      await page.goto("system/support");
      await expect(page.getByRole("table", { name: "공지 목록" })).toContainText("정기 점검");
      await expect.poll(() => violations(page)).toEqual([]);
      expect(await noOverflow(page)).toBe(true);
      await page.screenshot({ path: info.outputPath("admin-notices.png"), fullPage: true });

      await page.getByRole("button", { name: "공지 작성" }).click();
      const editor = page.getByRole("dialog", { name: "공지 작성" });
      await editor.getByLabel("제목").fill("미리보기 제목");
      await expect.poll(() => violations(page)).toEqual([]);
      await page.screenshot({ path: info.outputPath("admin-notice-editor.png") });
      await editor.getByLabel("제목").fill("");
      await editor.getByRole("button", { name: "취소" }).click();
      await expect(editor).toBeHidden();

      await page.goto("system/support?tab=feedback&item=inquiry-1");
      const sheet = page.getByRole("dialog", { name: "키가 401 을 받습니다" });
      await expect(sheet).toContainText("person@example.invalid");
      await expect.poll(() => violations(page)).toEqual([]);
      await page.screenshot({ path: info.outputPath("admin-inquiry.png") });
      await sheet.getByRole("button", { name: "닫기", exact: true }).click();
      await expect(sheet).toBeHidden();
      await expect.poll(() => violations(page)).toEqual([]);
      expect(await noOverflow(page)).toBe(true);
      await page.screenshot({ path: info.outputPath("admin-feedback.png"), fullPage: true });
      fixture.check();
    });
  }
}
