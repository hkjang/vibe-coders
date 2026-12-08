// Captures the console user and administrator guide screenshots from a disposable gateway
// that seed.mjs has filled. Screens are only read here (plus one playground prompt and a
// few dialogs that are opened and cancelled). Usage:
//   node capture.mjs <gatewayURL> <outDir> [only-file-prefix]
import { createRequire } from "node:module";
import { mkdirSync } from "node:fs";
import { fileURLToPath } from "node:url";

const require = createRequire(fileURLToPath(new URL("../../../web/package.json", import.meta.url)));
const { chromium } = require("@playwright/test");

const base = process.argv[2] ?? "http://127.0.0.1:18789";
const out = process.argv[3] ?? fileURLToPath(new URL("shots", import.meta.url));
const only = process.argv[4] ?? "";
mkdirSync(out, { recursive: true });

const ADMIN = { email: "admin@example.com", password: "Guide-Admin-1234!" };
const USER = { email: "hong@example.com", password: "Guide-User-1234!" };

async function settle(page, extra = 600) {
  await page.waitForLoadState("networkidle", { timeout: 8000 }).catch(() => {});
  await page
    .waitForFunction(() => document.querySelectorAll(".page-state .skeleton, .skeleton").length === 0, null, { timeout: 12000 })
    .catch(() => {});
  await page.locator("[data-sonner-toast]").first().waitFor({ state: "detached", timeout: 8000 }).catch(() => {});
  await page.waitForTimeout(extra);
}

async function maskSecrets(page) {
  await page.evaluate(() => {
    const walker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
    for (let node = walker.nextNode(); node; node = walker.nextNode()) {
      node.nodeValue = node.nodeValue.replace(/(vc_sk_)[A-Za-z0-9_-]{6,}/g, "$1••••••••••••••••");
    }
  });
}

async function login(page, who) {
  await page.goto(base + "/app/login");
  await page.getByLabel(/이메일|Email/).fill(who.email);
  await page.getByLabel(/비밀번호|Password/).fill(who.password);
  await page.getByRole("button", { name: /^로그인$|^Sign in$/ }).click();
  await page.waitForURL((url) => !url.pathname.endsWith("/login"), { timeout: 15000 });
  await settle(page);
}

async function dismissNotice(page) {
  const close = page.getByRole("button", { name: "공지 닫기 (읽음으로 표시)" });
  if (await close.count()) {
    await close.first().click();
    await page.waitForTimeout(400);
  }
}

// Scrolls the page so the card with this exact heading sits just under the header.
async function scrollToHeading(page, text, offset = 70) {
  await page.evaluate(({ text, offset }) => {
    const el = [...document.querySelectorAll("h1, h2, h3, legend")].find((node) => node.textContent.trim() === text);
    if (!el) throw new Error("heading not found: " + text);
    const box = el.closest("section, .card, .section-card") ?? el;
    let scroller = box.parentElement;
    while (scroller && !(scroller.scrollHeight > scroller.clientHeight + 2 && /(auto|scroll)/.test(getComputedStyle(scroller).overflowY))) scroller = scroller.parentElement;
    scroller = scroller ?? document.scrollingElement;
    const top = box.getBoundingClientRect().top - (scroller === document.scrollingElement ? 0 : scroller.getBoundingClientRect().top);
    scroller.scrollBy(0, top - offset);
  }, { text, offset });
  await page.waitForTimeout(400);
}

const VIEWPORT = { width: 1280, height: 960 };
const userMenu = (page) => page.locator("header details").filter({ hasText: "내 권한 확인" }).first().locator(":scope > summary");
// The menu's guide list starts folded; the guides show it open.
const openMenuGuides = async (page) => {
  await userMenu(page).click();
  await page.locator("header summary.guide-links-summary").click();
  await page.locator("header .user-card strong").hover(); // no hover tint on the row
};

// file: <guide>-<nn>-<screen>. who: anon | user | admin.
const shots = [
  // ---- user guide ----
  { file: "u01-login", who: "anon", path: "/app/login" },
  { file: "u02-dashboard", who: "user", path: "/app/console", keepNotice: true },
  { file: "u03-menu", who: "user", path: "/app/console", keepNotice: true, act: async (p) => { await openMenuGuides(p); await p.getByRole("link", { name: /사용자 가이드 열기/ }).waitFor(); } },
  { file: "u04-palette", who: "user", path: "/app/console", act: async (p) => { await p.keyboard.press("Control+k"); await p.getByRole("dialog").first().waitFor(); await p.keyboard.type("사용"); } },
  { file: "u05-keys", who: "user", path: "/app/console/keys" },
  { file: "u06-key-dialog", who: "user", path: "/app/console/keys", viewport: { width: 1280, height: 1100 }, act: async (p) => {
      await p.getByRole("button", { name: "키 발급" }).first().click();
      const dialog = p.getByRole("dialog");
      await dialog.getByLabel(/키 이름/).fill("주간 보고서 요약");
      await dialog.getByLabel(/ITSM SR 번호/).fill("SR-2026-000200");
      await dialog.getByRole("button", { name: "SR 확인" }).click();
      await dialog.getByText(/ITSM 확인됨/).first().waitFor({ timeout: 10000 });
    }, after: async (p) => { await p.keyboard.press("Escape"); } },
  { file: "u07-playground", who: "user", path: "/app/console/playground", act: async (p) => {
      await p.getByPlaceholder("메시지를 입력하세요").fill("파이썬으로 CSV 파일의 열 합계를 구하는 함수를 짜줘");
      await p.getByRole("button", { name: "보내기", exact: true }).click();
      await p.getByRole("button", { name: "답변 다시 생성" }).first().waitFor({ timeout: 20000 }).catch(() => {});
      await p.waitForTimeout(800);
    } },
  { file: "u91-key-rotate", who: "user", path: "/app/console/keys", act: async (p) => {
      await p.getByRole("button", { name: "회전", exact: true }).first().click();
      await p.getByRole("dialog").first().waitFor();
    }, after: async (p) => { await p.keyboard.press("Escape"); } },
  { file: "u92-key-connect", who: "user", path: "/app/console/keys", act: async (p) => {
      const load = p.getByRole("button", { name: "설정 불러오기" });
      await load.scrollIntoViewIfNeeded();
      await load.click();
      await p.getByText("모델 API 주소").first().waitFor({ timeout: 10000 });
      await p.getByRole("heading", { name: "개발 도구 연결" }).first().evaluate((el) => el.scrollIntoView({ block: "start" }));
      await p.evaluate(() => window.scrollBy(0, -70));
    } },
  { file: "u08-usage", who: "user", path: "/app/console/usage" },
  { file: "u09-cost", who: "user", path: "/app/console/cost" },
  { file: "u10-capacity", who: "user", path: "/app/console/capacity" },
  { file: "u11-logs", who: "user", path: "/app/console/logs" },
  { file: "u12-limits", who: "user", path: "/app/console/limits" },
  { file: "u13-rate-limits", who: "user", path: "/app/console/rate-limits" },
  { file: "u14-notices", who: "user", path: "/app/console/notices" },
  { file: "u15-feedback", who: "user", path: "/app/console/feedback" },
  { file: "u16-contact", who: "user", path: "/app/console/contact" },
  { file: "u17-docs", who: "user", path: "/app/console/docs" },
  // ---- admin guide ----
  { file: "a01-overview", who: "admin", path: "/app/overview" },
  { file: "a02-palette", who: "admin", path: "/app/overview", act: async (p) => { await p.keyboard.press("Control+k"); await p.getByRole("dialog").first().waitFor(); await p.keyboard.type("한도"); } },
  { file: "a03-menu", who: "admin", path: "/app/overview", act: async (p) => { await openMenuGuides(p); await p.getByRole("link", { name: /관리자 가이드 열기/ }).waitFor(); } },
  { file: "a03b-user-mode", who: "admin", path: "/app/overview", act: async (p) => { await p.getByRole("button", { name: /사용자 모드로 보기/ }).first().click(); await p.waitForTimeout(800); }, after: async (p) => { const back = p.getByRole("button", { name: /관리자 모드|관리자 화면으로|사용자 모드 끝/ }); if (await back.count()) await back.first().click(); } },
  { file: "a05-me", who: "admin", path: "/app/me" },
  { file: "a80-team", who: "admin", path: "/app/team?team=고객지원팀" },
  { file: "a10-gateway-health", who: "admin", path: "/app/gateway/health" },
  { file: "a11-providers", who: "admin", path: "/app/gateway/providers" },
  { file: "a12-models", who: "admin", path: "/app/gateway/models" },
  { file: "a13-chat", who: "admin", path: "/app/gateway/chat" },
  { file: "a14-routing", who: "admin", path: "/app/routing/rules" },
  { file: "a81-rule-dialog", who: "admin", path: "/app/routing/rules", act: async (p) => {
      await p.getByRole("button", { name: /규칙 추가/ }).first().click();
      await p.getByRole("dialog").first().waitFor();
    }, after: async (p) => { await p.keyboard.press("Escape"); } },
  { file: "a15-routing-dynamic", who: "admin", path: "/app/routing/dynamic" },
  { file: "a20-requests", who: "admin", path: "/app/observability/requests" },
  // One request's detail, opened from the list narrowed to its trace ID (the value of X-Request-ID).
  { file: "a82-request-detail", who: "admin", path: "/app/observability/requests", act: async (p) => {
      const detail = (n = 0) => p.getByRole("button", { name: /번째 요청 .* 상세 보기/ }).nth(n);
      // The newest rows may be playground calls (trace_playground_…); take the first API call.
      let trace;
      for (let n = 0; n < 8 && !trace; n += 1) {
        await detail(n).click();
        await p.getByRole("dialog").first().getByText(/^trace_\w+$/).first().waitFor({ timeout: 10000 });
        trace = (await p.getByRole("dialog").first().innerText()).match(/trace_[0-9a-f]{16,}/)?.[0];
        await p.keyboard.press("Escape");
        await p.getByRole("dialog").first().waitFor({ state: "detached" });
      }
      if (!trace) throw new Error("no API call among the newest requests");
      await p.goto(`${base}/app/observability/requests?trace_id=${trace}`);
      await settle(p);
      await detail().click();
      await p.getByRole("dialog").first().waitFor();
    }, after: async (p) => { await p.keyboard.press("Escape"); } },
  { file: "a21-traces", who: "admin", path: "/app/observability/traces" },
  { file: "a22-sessions", who: "admin", path: "/app/observability/sessions" },
  { file: "a23-io", who: "admin", path: "/app/observability/io" },
  { file: "a24-xview", who: "admin", path: "/app/observability/xview" },
  { file: "a25-llm", who: "admin", path: "/app/observability/llm" },
  { file: "a26-probes", who: "admin", path: "/app/observability/probes" },
  { file: "a30-users", who: "admin", path: "/app/access/users" },
  { file: "a9x-user-dialog", who: "admin", path: "/app/access/users", act: async (p) => { await p.getByRole("button", { name: "사용자 등록" }).first().click(); await p.getByRole("dialog").first().waitFor(); }, after: async (p) => { await p.keyboard.press("Escape"); } },
  { file: "a30b-teams", who: "admin", path: "/app/access/users?tab=teams" },
  { file: "a30c-keys", who: "admin", path: "/app/access/users?tab=keys" },
  { file: "a30d-key-dialog", who: "admin", path: "/app/access/users?tab=keys", viewport: { width: 1280, height: 1200 }, act: async (p) => { await p.getByRole("button", { name: /키 발급/ }).first().click(); await p.getByRole("dialog").first().waitFor(); }, after: async (p) => { await p.keyboard.press("Escape"); } },
  { file: "a30e-quotas", who: "admin", path: "/app/access/users?tab=quotas" },
  { file: "a30f-roles", who: "admin", path: "/app/access/users?tab=roles" },
  { file: "a31-itsm", who: "admin", path: "/app/access/itsm-sr" },
  { file: "a9x-itsm-verify", who: "admin", path: "/app/access/itsm-sr", act: (p) => scrollToHeading(p, "확인 URL") },
  { file: "a9x-itsm-fields", who: "admin", path: "/app/access/itsm-sr", act: (p) => scrollToHeading(p, "반환 필드") },
  { file: "a32-limits", who: "admin", path: "/app/finops/limits" },
  { file: "a9x-limit-sheet", who: "admin", path: "/app/finops/limits", viewport: { width: 1280, height: 1100 }, act: async (p) => { await p.getByRole("button", { name: /hong@example.com.*한도 열기|홍길동.*한도 열기/ }).first().click(); await p.getByRole("dialog").first().waitFor(); }, after: async (p) => { await p.keyboard.press("Escape"); } },
  { file: "a33-finops", who: "admin", path: "/app/finops" },
  { file: "a40-security", who: "admin", path: "/app/security" },
  { file: "a41-dlp", who: "admin", path: "/app/dlp" },
  { file: "a42-redteam", who: "admin", path: "/app/redteam" },
  { file: "a43-sandbox", who: "admin", path: "/app/sandbox" },
  { file: "a44-policies", who: "admin", path: "/app/governance/policies" },
  { file: "a45-remediation", who: "admin", path: "/app/governance/remediation" },
  { file: "a46-reports", who: "admin", path: "/app/governance/reports" },
  { file: "a47-assets", who: "admin", path: "/app/governance/assets" },
  { file: "a50-prompt-lab", who: "admin", path: "/app/prompts/lab" },
  { file: "a51-prompt-library", who: "admin", path: "/app/prompts/library" },
  { file: "a52-regression", who: "admin", path: "/app/prompts/regression" },
  { file: "a53-mcp", who: "admin", path: "/app/mcp" },
  { file: "a54-mcp-gateway", who: "admin", path: "/app/mcp-gateway" },
  { file: "a55-agents", who: "admin", path: "/app/agents/registry" },
  { file: "a56-workflows", who: "admin", path: "/app/agents/workflows" },
  { file: "a57-apps", who: "admin", path: "/app/agents/apps" },
  { file: "a58-skills", who: "admin", path: "/app/agents/skills" },
  { file: "a60-text2sql", who: "admin", path: "/app/text2sql" },
  { file: "a61-warehouse", who: "admin", path: "/app/data/warehouse" },
  { file: "a62-data-products", who: "admin", path: "/app/data/products" },
  { file: "a63-insights", who: "admin", path: "/app/insights/usage" },
  { file: "a64-classification", who: "admin", path: "/app/insights/classification" },
  { file: "a70-system-health", who: "admin", path: "/app/system/health" },
  { file: "a71-secrets", who: "admin", path: "/app/system/secrets" },
  { file: "a72-settings", who: "admin", path: "/app/system/settings" },
  { file: "a73-support", who: "admin", path: "/app/system/support" },
  { file: "a73b-inquiries", who: "admin", path: "/app/system/support?tab=feedback" },
  { file: "a9x-notice-dialog", who: "admin", path: "/app/system/support", viewport: { width: 1280, height: 1100 }, act: async (p) => { await p.getByRole("button", { name: /공지 작성/ }).first().click(); await p.getByRole("dialog").first().waitFor(); }, after: async (p) => { await p.keyboard.press("Escape"); } },
  { file: "a9x-inquiry-sheet", who: "admin", path: "/app/system/support?tab=feedback", viewport: { width: 1280, height: 760 }, act: async (p) => { await p.getByRole("button", { name: /^429 오류가 자주 납니다 열기/ }).first().click(); await p.getByRole("dialog").first().waitFor(); }, after: async (p) => { await p.keyboard.press("Escape"); } },
];

const browser = await chromium.launch();
const contexts = {};
async function pageFor(who) {
  if (contexts[who]) return contexts[who];
  const context = await browser.newContext({ viewport: VIEWPORT, deviceScaleFactor: 2, locale: "ko-KR", timezoneId: "Asia/Seoul" });
  const page = await context.newPage();
  if (who === "user") await login(page, USER);
  if (who === "admin") await login(page, ADMIN);
  contexts[who] = page;
  return page;
}

const failures = [];
for (const shot of shots) {
  if (only && !shot.file.startsWith(only)) continue;
  try {
    const page = await pageFor(shot.who);
    await page.setViewportSize(shot.viewport ?? VIEWPORT);
    await page.goto(base + shot.path);
    await settle(page);
    if (!shot.keepNotice && shot.who !== "anon") await dismissNotice(page);
    if (shot.act) {
      await shot.act(page);
      await settle(page, 500);
    }
    await maskSecrets(page);
    const errors = await page.locator('[role="alert"].page-state-error').count();
    if (errors) failures.push(`${shot.file}: page shows an error state`);
    await page.screenshot({ path: `${out}/${shot.file}.png`, animations: "disabled" });
    console.log("captured", shot.file, page.url().replace(base, ""));
    if (shot.after) await shot.after(page);
  } catch (error) {
    failures.push(`${shot.file}: ${String(error.message ?? error).split("\n")[0]}`);
    console.log("FAILED", shot.file, String(error.message ?? error).split("\n")[0]);
  }
}
await browser.close();
if (failures.length) {
  console.log("\n" + failures.join("\n"));
  process.exitCode = 1;
}
