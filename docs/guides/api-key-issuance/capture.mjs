// Captures the API key guide screenshots from a live gateway and the fake ITSM
// (fake_itsm.py). See README.md. Usage: node capture.mjs <gatewayURL> <outDir> <itsmCheckURL>
import { createRequire } from "node:module";
import { mkdirSync } from "node:fs";
import { fileURLToPath } from "node:url";

const require = createRequire(fileURLToPath(new URL("../../../web/package.json", import.meta.url)));
const { chromium } = require("@playwright/test");

const base = process.argv[2] ?? "http://127.0.0.1:18689";
const out = process.argv[3] ?? fileURLToPath(new URL("shots", import.meta.url));
const itsm = process.argv[4] ?? "http://127.0.0.1:18690/api/sr/check";
mkdirSync(out, { recursive: true });

const ADMIN = { email: "admin@example.com", password: "Guide-Admin-1234!" };
const USER = { email: "hong@example.com", password: "Guide-User-1234!", name: "홍길동" };

async function api(method, path, token, body) {
  const response = await fetch(base + path, {
    method,
    headers: { "Content-Type": "application/json", ...(token ? { Authorization: `Bearer ${token}` } : {}) },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  const text = await response.text();
  let json = {};
  try {
    json = JSON.parse(text);
  } catch {}
  if (!response.ok && response.status !== 409) throw new Error(`${method} ${path} -> ${response.status} ${text}`);
  return json;
}

async function setup() {
  const { access_token: admin } = await api("POST", "/auth/login", null, ADMIN);
  await api("POST", "/admin/teams", admin, { id: "support", name: "고객지원팀" });
  await api("POST", "/admin/users", admin, { email: USER.email, password: USER.password, name: USER.name, role: "developer", team_id: "support" });
  const current = await api("GET", "/admin/itsm-sr/config", admin);
  const config = {
    ...current.config,
    required: true,
    help_text: "ITSM에서 승인된 AI API 사용 신청(SR) 번호를 입력하세요.",
    placeholder: "예: SR-2026-000123",
    pattern: "^SR-[0-9A-Z]{4}-[0-9]{6}$",
    verify: {
      ...current.config.verify,
      enabled: true,
      url: itsm,
      method: "GET",
      sr_param: "sr_id",
      send_requester: true,
      timeout_ms: 5000,
      result_path: "result",
      message_path: "message",
      on_error: "reject",
      auth: { enabled: true, header: "Authorization", scheme: "Bearer", key_set: false },
    },
    fields: [
      { key: "purpose", label: "활용 목적", path: "data.purpose", type: "string", required: true, apply: "none" },
      { key: "dept", label: "신청 부서", path: "data.dept", type: "string", required: false, apply: "none" },
      { key: "rpm", label: "호출 요청 한도(분당)", path: "data.rpm", type: "number", required: false, apply: "rpm" },
      { key: "tokens", label: "토큰 한도(월)", path: "data.monthly_tokens", type: "number", required: false, apply: "monthly_tokens" },
      { key: "apis", label: "활용 API 종류", path: "data.apis", type: "list", required: false, apply: "scopes", value_map: { chat: "chat:completion", embedding: "embeddings:create" } },
      { key: "until", label: "사용 기간", path: "data.until", type: "string", required: false, apply: "expires_at" },
    ],
  };
  await api("PUT", "/admin/itsm-sr/config", admin, { config, expected_version: current.version, auth_key: "itsm-demo-token" });
  return admin;
}

async function shot(target, name, options = {}) {
  await target.screenshot({ path: `${out}/${name}.png`, animations: "disabled", ...options });
  console.log("captured", name);
}

async function login(page, who) {
  await page.goto(base + "/app/login");
  await page.getByLabel(/이메일|Email/).fill(who.email);
  await page.getByLabel(/비밀번호|Password/).fill(who.password);
  await page.getByRole("button", { name: /^로그인$|^Sign in$/ }).click();
  await page.waitForURL((url) => !url.pathname.endsWith("/login"), { timeout: 15000 });
}

async function maskSecrets(page) {
  await page.evaluate(() => {
    const walker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
    for (let node = walker.nextNode(); node; node = walker.nextNode()) {
      node.nodeValue = node.nodeValue.replace(/(vc_sk_)[A-Za-z0-9_-]{6,}/g, "$1••••••••••••••••••••••••");
    }
    for (const input of document.querySelectorAll("input, textarea")) {
      if (/vc_sk_/.test(input.value)) input.value = "vc_sk_••••••••••••••••••••••••";
    }
  });
}

const admin = await setup();
const browser = await chromium.launch();
const context = await browser.newContext({ viewport: { width: 1280, height: 820 }, deviceScaleFactor: 2, locale: "ko-KR", timezoneId: "Asia/Seoul" });
const page = await context.newPage();

// 1. Login screen with the guide link.
await page.goto(base + "/app/login");
await page.getByRole("link", { name: /API 키 발급 가이드 열기/ }).waitFor();
await shot(page, "01-login");

// 2. The user's keys page.
await login(page, USER);
await page.goto(base + "/app/console/keys");
await page.getByRole("button", { name: "키 발급" }).first().waitFor();
await page.waitForTimeout(600);
await shot(page, "02-keys-empty", { scale: "css" });

// 3. Issue dialog with name and SR number. A tall viewport keeps the whole dialog visible.
await page.setViewportSize({ width: 1280, height: 1700 });
await page.getByRole("button", { name: "키 발급" }).first().click();
const dialog = page.getByRole("dialog");
await dialog.waitFor();
await dialog.getByLabel(/키 이름/).fill("상담 요약 봇");
await dialog.getByLabel(/ITSM SR 번호/).fill("SR-2026-000123");
await page.waitForTimeout(300);
await shot(dialog, "03-dialog");

// 4. SR check result.
await dialog.getByRole("button", { name: "SR 확인" }).click();
await dialog.getByText(/ITSM 확인됨/).first().waitFor({ timeout: 10000 });
await page.waitForTimeout(300);
await shot(dialog, "04-verified");

// 5. Issue and the one-time secret.
await dialog.getByRole("button", { name: /^발급$|^키 발급$|발급하기/ }).last().click();
const secretDialog = page.getByRole("dialog").filter({ hasText: /비밀값/ });
await secretDialog.waitFor({ timeout: 10000 });
await maskSecrets(page);
await page.waitForTimeout(300);
await shot(secretDialog, "05-secret");
await secretDialog.getByRole("button", { name: /닫기|확인했습니다|완료/ }).first().click();

// 6. The list with the SR (after the toast is gone).
await page.setViewportSize({ width: 1280, height: 820 });
await page.locator("[data-sonner-toast]").first().waitFor({ state: "detached", timeout: 15000 }).catch(() => {});
await page.waitForTimeout(800);
await maskSecrets(page);
await shot(page, "06-list", { scale: "css" });

// 7. A pending SR is rejected.
await page.setViewportSize({ width: 1280, height: 1500 });
await page.getByRole("button", { name: "키 발급" }).first().click();
const dialog2 = page.getByRole("dialog");
await dialog2.getByLabel(/키 이름/).fill("테스트 키");
await dialog2.getByLabel(/ITSM SR 번호/).fill("SR-PEND-000001");
await dialog2.getByRole("button", { name: "SR 확인" }).click();
await dialog2.getByText(/승인하지 않았|결재 대기/).first().waitFor({ timeout: 10000 });
await page.waitForTimeout(300);
await shot(dialog2, "07-rejected");
await dialog2.getByRole("button", { name: /^취소$|^닫기$/ }).first().click();
await dialog2.waitFor({ state: "detached", timeout: 10000 });
await page.setViewportSize({ width: 1280, height: 820 });

// 8. Profile menu with the guide.
await page.waitForTimeout(400);
const menu = page.locator("header details").filter({ hasText: "내 권한 확인" }).first();
await page.locator(".dialog-overlay").first().waitFor({ state: "detached", timeout: 10000 }).catch(() => {});
await page.reload();
await page.getByRole("button", { name: "키 발급" }).first().waitFor();
await page.locator("[data-sonner-toast]").first().waitFor({ state: "detached", timeout: 15000 }).catch(() => {});
await menu.locator("summary").click();
await page.getByRole("link", { name: /API 키 발급 가이드 열기/ }).waitFor();
await page.waitForTimeout(300);
await shot(page, "08-menu");

// 9. Admin settings.
const adminContext = await browser.newContext({ viewport: { width: 1280, height: 1400 }, deviceScaleFactor: 2, locale: "ko-KR", timezoneId: "Asia/Seoul" });
const adminPage = await adminContext.newPage();
await login(adminPage, ADMIN);
await adminPage.goto(base + "/app/access/itsm-sr");
await adminPage.getByText(/확인 URL/).first().waitFor({ timeout: 15000 });
await adminPage.waitForTimeout(800);
await shot(adminPage, "09-admin", { scale: "css" });
const fieldsCard = adminPage.getByRole("heading", { name: "반환 필드" }).locator("xpath=ancestor::*[contains(concat(' ', normalize-space(@class), ' '), ' card') or self::section][1]");
await fieldsCard.scrollIntoViewIfNeeded();
await adminPage.waitForTimeout(400);
await shot(fieldsCard, "10-admin-fields", { scale: "css" });

await browser.close();
void admin;
