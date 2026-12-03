import { expect, test as base, type BrowserContext, type Locator, type Page } from "@playwright/test";

import type { UiBootstrapResponse } from "../../src/shared/api/generated";

const targetUrl = "/app/access/users?tab=keys";
const guardTitle = "저장하지 않은 변경사항이 있습니다";
// A forward-compatibility fixture: preservation means forwarding the value,
// not promising that the current server accepts arbitrary scope identifiers.
const unknownScope = "fixture:extension:retained-permission-with-a-long-synthetic-identifier";
const knownScopes = [
  "chat:completion",
  "embeddings:create",
  "models:read",
  "admin:read",
  "admin:write",
  "routing:read",
  "routing:write",
  "observability:read",
  "costs:read",
  "security:read",
  "mcp:use",
  "mcp:admin",
  "team:read",
];
const user = {
  id: "scope-drafts-e2e-admin",
  email: "scope-drafts@example.invalid",
  name: "권한 초안 운영자",
  role: "admin",
  roles: ["admin"],
  team_id: "fixture-team",
  scopes: ["admin:read", "admin:write"],
  features: { "access.users": true, "gateway.providers": true },
};

interface PublicKey {
  revision: string;
  id: string;
  name: string;
  owner: string;
  team: string;
  role: string;
  status: string;
  scopes: string[];
}

function publicKey(id: string, name: string, scopes: string[]): PublicKey {
  return {
    revision: "a".repeat(64),
    id,
    name,
    owner: "fixture-owner",
    team: "fixture-team",
    role: "developer",
    status: "active",
    scopes,
  };
}

const alpha = publicKey("public-scope-key-alpha", "scope-draft-alpha", ["models:read", unknownScope]);
const beta = publicKey("public-scope-key-beta", "scope-draft-beta", ["models:read"]);
const emptyScopes = publicKey("public-scope-key-empty", "scope-draft-empty", []);
const review = { reason: "운영 권한 정비", expected_revision: alpha.revision };

async function confirmEdit(form: Locator) {
  await form.getByRole("textbox", { name: "변경 사유", exact: true }).fill(review.reason);
  await form.getByRole("checkbox", { name: /변경 내용과 영향을 확인했습니다/u }).check();
}

function bootstrap(authenticated: boolean): UiBootstrapResponse {
  return {
    backend_version: "v0.86.10",
    ui_version: "scope-drafts-e2e",
    api_version: "v1",
    ui: {
      enabled: true,
      default_entry: targetUrl,
      legacy_fallback: true,
      feedback_enabled: false,
      telemetry_enabled: false,
    },
    authentication: {
      enabled: true,
      authenticated,
      mode: "session",
      keycloak_enabled: false,
      allow_local_login: true,
      sso_login_url: "/auth/keycloak/login",
    },
    ...(authenticated ? { user } : {}),
    capabilities: { raw_prompt_view: false },
    roles: authenticated ? user.roles : [],
    permissions: authenticated ? user.scopes : [],
    allowed_features: authenticated ? ["access.users", "gateway.providers"] : [],
    migration_registry: [
      {
        feature_id: "access.users",
        title: "사용자와 팀",
        app_path: "/app/access/users",
        legacy_path: "/admin#/users",
        status: "preview",
        risk_level: "medium",
        required_permission: "admin:read",
        read_only: false,
        enabled_roles: ["admin"],
        rollout_percent: 100,
        fallback_enabled: true,
        minimum_api_version: "v0.84.0",
        available: authenticated,
      },
      {
        feature_id: "gateway.providers",
        title: "AI 공급자",
        app_path: "/app/gateway/providers",
        legacy_path: "/admin#/settings",
        status: "preview",
        risk_level: "medium",
        required_permission: "admin:read",
        read_only: false,
        enabled_roles: ["admin"],
        rollout_percent: 100,
        fallback_enabled: true,
        minimum_api_version: "v0.84.0",
        available: authenticated,
      },
    ],
    system_status: { status: "healthy" },
    legacy_route_map: {
      "/app/access/users": "/admin#/users",
      "/app/gateway/providers": "/admin#/settings",
    },
  };
}

async function installGateway(context: BrowserContext) {
  const sessions = new Map<string, string>();
  const unexpected: string[] = [];
  const saves: { id: string; body: { scopes: string[]; review: typeof review } }[] = [];
  let keys = structuredClone([alpha, beta, emptyScopes]);
  let reads = 0;
  let catalogScopes = [...knownScopes, unknownScope];
  let catalogReads = 0;
  let catalogStatus = 200;
  let catalogGate: Promise<void> | undefined;
  let releaseCatalog: (() => void) | undefined;
  let loginCount = 0;
  let logoutCount = 0;
  let logoutResponseCount = 0;
  let saveStatus = 200;
  let saveGate: Promise<void> | undefined;
  let releaseSave: (() => void) | undefined;
  let logoutGate: Promise<void> | undefined;
  let releaseLogout: (() => void) | undefined;

  await context.route("**/*", async (route) => {
    const request = route.request();
    const path = new URL(request.url()).pathname;
    const call = `${request.method()} ${path}`;
    const authorization = request.headers().authorization ?? "";
    const authenticated = sessions.has(authorization);
    const json = (body: unknown, status = 200, requestId = "req-key-scope-draft") =>
      route.fulfill({
        status,
        contentType: "application/json",
        headers: { "X-Request-ID": requestId },
        body: JSON.stringify(body),
      });

    if (call === "POST /auth/login") {
      expect(request.postDataJSON()).toEqual({ email: user.email, password: "public-test-password" });
      loginCount += 1;
      const access = `public-scope-access-${loginCount}`;
      const refresh = `public-scope-refresh-${loginCount}`;
      sessions.set(`Bearer ${access}`, refresh);
      return json({
        access_token: access,
        refresh_token: refresh,
        token_type: "Bearer",
        expires_in: 3600,
        refresh_expires_in: 7200,
        user,
      });
    }
    if (call === "GET /admin/ui-bootstrap") return json(bootstrap(authenticated));
    if (call === "GET /health") return json({ status: "ok" });
    if (call === "GET /ready") return json({ status: "ready" });
    if (path.startsWith("/admin/") || path.startsWith("/auth/")) {
      if (!authenticated) {
        unexpected.push(`unauthorized ${call}`);
        return json({ error: { message: "fixture authentication required" } }, 401);
      }
      if (call === "POST /auth/logout") {
        expect(request.postDataJSON()).toEqual({ refresh_token: sessions.get(authorization) });
        logoutCount += 1;
        sessions.delete(authorization);
        if (logoutGate) await logoutGate;
        await json({ ok: true });
        logoutResponseCount += 1;
        return;
      }
      if (call === "GET /admin/api-keys") {
        reads += 1;
        return json({ api_keys: keys, edit_review_supported: true });
      }
      if (call === "GET /admin/roles") {
        catalogReads += 1;
        const status = catalogStatus;
        const snapshot = [...catalogScopes];
        if (catalogGate) await catalogGate;
        return status === 200
          ? json({ roles: [], all_scopes: snapshot }, status, "req-key-scope-catalog")
          : json(
              { error: { message: "fixture scope catalog failed", code: "scope_catalog_failed" } },
              status,
              "req-key-scope-catalog",
            );
      }
      if (call === "GET /admin/users") return json({ users: [], auth_users: [], team_names: {} });
      if (call === "GET /admin/benchmark/users") return json({ users: [] });
      if (call === "GET /admin/providers") return json({ providers: [] });
      if (call === "GET /admin/providers/slo")
        return json({ slos: [], evaluations: [], since: "2026-09-30T00:00:00Z" });

      const id = path.match(/^\/admin\/api-keys\/([^/]+)$/u)?.[1];
      if (request.method() === "PATCH" && id) {
        const body = request.postDataJSON() as { scopes: string[]; review: typeof review };
        // Only public fixture IDs and permissions enter this suite; no key secret is issued.
        expect(keys.some((key) => key.id === id)).toBe(true);
        expect(Object.keys(body)).toEqual(["scopes", "review"]);
        expect(body.review.reason).toBe(review.reason);
        expect(Array.isArray(body.scopes)).toBe(true);
        const snapshot = structuredClone({ id, body });
        saves.push(snapshot);
        const status = saveStatus;
        if (saveGate) await saveGate;
        if (status !== 200)
          return json({ error: { message: "fixture scope save failed", code: "scope_save_failed" } }, status);
        if (keys.find((key) => key.id === id)?.revision !== body.review.expected_revision)
          return json({ error: { message: "key changed", code: "key_update_conflict" } }, 409);
        keys = keys.map((key) =>
          key.id === id ? { ...key, scopes: [...snapshot.body.scopes], revision: "b".repeat(64) } : key,
        );
        return json(keys.find((key) => key.id === id));
      }
      unexpected.push(call);
      return json({ error: { message: "unexpected fixture request" } }, 501);
    }
    return route.continue();
  });

  return {
    unexpected,
    saves,
    reads: () => reads,
    catalogReads: () => catalogReads,
    replaceCatalog: (next: readonly string[]) => {
      catalogScopes = [...next];
    },
    failCatalog: () => {
      catalogStatus = 503;
    },
    succeedCatalog: () => {
      catalogStatus = 200;
    },
    holdCatalogs: () => {
      catalogGate = new Promise<void>((resolve) => {
        releaseCatalog = resolve;
      });
    },
    releaseCatalogs: () => releaseCatalog?.(),
    logoutCount: () => logoutCount,
    logoutResponseCount: () => logoutResponseCount,
    replaceKeys: (next: PublicKey[]) => {
      keys = structuredClone(next);
    },
    failSaves: () => {
      saveStatus = 503;
    },
    succeedSaves: () => {
      saveStatus = 200;
    },
    holdSaves: () => {
      saveGate = new Promise<void>((resolve) => {
        releaseSave = resolve;
      });
    },
    releaseSaves: () => releaseSave?.(),
    holdLogouts: () => {
      logoutGate = new Promise<void>((resolve) => {
        releaseLogout = resolve;
      });
    },
    releaseLogouts: () => releaseLogout?.(),
  };
}

type Gateway = Awaited<ReturnType<typeof installGateway>>;
const test = base.extend<{ gateway: Gateway }>({
  gateway: async ({ context }, run) => {
    const gateway = await installGateway(context);
    try {
      await run(gateway);
    } finally {
      gateway.releaseCatalogs();
      gateway.releaseSaves();
      gateway.releaseLogouts();
      expect(gateway.unexpected).toEqual([]);
    }
  },
});

const guard = (page: Page) => page.getByRole("alertdialog", { name: guardTitle });
const scope = (form: Locator, id: string) => form.getByRole("checkbox", { name: new RegExp(id, "u") });
const scopeTrigger = (page: Page, keyName = alpha.name) =>
  page
    .getByRole("row")
    .filter({ has: page.getByText(keyName, { exact: true }) })
    .getByRole("button", { name: "권한 수정", exact: true });

async function signIn(page: Page) {
  await expect(page.getByRole("heading", { name: "관리자 로그인" })).toBeVisible();
  await page.getByLabel("이메일", { exact: true }).fill(user.email);
  await page.getByLabel("비밀번호", { exact: true }).fill("public-test-password");
  await page.getByRole("button", { name: "로그인", exact: true }).click();
  await expect(scopeTrigger(page)).toBeVisible();
}

async function login(page: Page) {
  await page.goto(`login?return_to=${encodeURIComponent(targetUrl)}`);
  await signIn(page);
}

test("키 정보 수정은 변경 전후와 사유를 검토한 필드만 보내고 입력 변경 시 확인을 해제한다", async ({
  page,
  gateway,
}) => {
  const writes: unknown[] = [];
  await page.route(`**/admin/api-keys/${alpha.id}`, async (route) => {
    expect(route.request().method()).toBe("PATCH");
    writes.push(route.request().postDataJSON());
    await route.fulfill({ json: { ...alpha, name: "검토한 새 이름" } });
  });
  await login(page);
  const trigger = page
    .getByRole("row")
    .filter({ has: page.getByText(alpha.name, { exact: true }) })
    .getByRole("button", { name: "수정", exact: true });
  await trigger.click();
  const form = page.getByRole("dialog", { name: "API 키 수정" });
  const name = form.getByRole("textbox", { name: "이름", exact: true });
  const save = form.getByRole("button", { name: "검토한 변경 저장" });
  await expect(save).toBeDisabled();
  await name.fill("검토한 새 이름");
  await expect(form.getByRole("region", { name: "변경 전후 비교" })).toContainText(alpha.name);
  await confirmEdit(form);
  await name.fill("다른 이름");
  await name.fill("검토한 새 이름");
  await expect(form.getByRole("checkbox", { name: /변경 내용과 영향을 확인했습니다/u })).not.toBeChecked();
  await save.click();
  expect(writes).toEqual([]);
  await confirmEdit(form);
  await save.click();
  await expect(form).toBeHidden();
  expect(writes).toEqual([{ name: "검토한 새 이름", review }]);
  expect(gateway.saves).toEqual([]);
  await expect(trigger).toBeFocused();
});

test("검토 수정을 지원하지 않는 서버는 기존 관리자 안내와 저장 차단을 제공한다", async ({
  page,
  gateway,
}) => {
  await page.route("**/admin/api-keys", (route) => route.fulfill({ json: { api_keys: [alpha] } }));
  await login(page);
  await page.getByRole("button", { name: "수정", exact: true }).click();
  const form = page.getByRole("dialog", { name: "API 키 수정" });
  await form.getByRole("textbox", { name: "이름", exact: true }).fill("구버전 초안");
  await expect(form).toContainText("구버전 서버에서는 기존 관리자 화면을 이용하세요");
  await expect(form.getByRole("button", { name: "검토한 변경 저장" })).toBeDisabled();
  await form.locator("form").evaluate((element) => (element as HTMLFormElement).requestSubmit());
  expect(gateway.saves).toEqual([]);
});

for (const mode of ["open", "legacy_token"] as const) {
  test(`사용자 객체 없는 ${mode} 인증에서도 키 목록을 조회한다`, async ({ page, gateway }) => {
    await page.route("**/admin/ui-bootstrap", async (route) => {
      const data = bootstrap(true);
      delete data.user;
      data.authentication = { ...data.authentication, enabled: false, mode };
      data.migration_registry = data.migration_registry.map((feature) => ({ ...feature, enabled_roles: [] }));
      await route.fulfill({ json: data });
    });
    await page.route("**/admin/api-keys", (route) => route.fulfill({ json: { api_keys: [alpha] } }));
    await page.goto(targetUrl);
    await expect(page.getByRole("table", { name: "프록시 API 키 목록" })).toBeVisible();
    await expect(page.getByRole("row", { name: new RegExp(alpha.name) })).toBeVisible();
    expect(gateway.saves).toEqual([]);
  });
}

test("확정된 폐기 충돌은 최신 버전·새 확인으로만 다시 제출한다", async ({ page, gateway }) => {
  let revision = "a".repeat(64);
  let writes = 0;
  await page.route("**/admin/api-keys", (route) =>
    route.fulfill({
      json: { api_keys: [{ ...alpha, revision }], revoke_review_supported: true },
    }),
  );
  await page.route(`**/admin/api-keys/${alpha.id}`, async (route) => {
    expect(route.request().method()).toBe("DELETE");
    expect(route.request().postDataJSON()).toEqual({ reason: "다시 검토", expected_revision: revision });
    writes++;
    if (writes === 1) {
      revision = "b".repeat(64);
      await route.fulfill({
        status: 409,
        json: { error: { code: "key_revoke_conflict", message: "public conflict" } },
      });
    } else await route.fulfill({ json: { id: alpha.id, status: "revoked" } });
  });
  await login(page);
  const trigger = page
    .getByRole("row", { name: new RegExp(alpha.name) })
    .getByRole("button", { name: "폐기", exact: true });
  for (let attempt = 1; attempt <= 2; attempt++) {
    await trigger.click();
    const dialog = page.getByRole("dialog", { name: "API 키 폐기", exact: true });
    const confirm = dialog.getByRole("button", { name: "폐기", exact: true });
    await expect(confirm).toBeDisabled();
    const targetInput = dialog.getByRole("textbox", { name: "확인 문구", exact: true });
    const reasonInput = dialog.getByRole("textbox", { name: "변경 사유", exact: true });
    await expect(targetInput).toHaveValue("");
    await expect(reasonInput).toHaveValue("");
    await targetInput.fill(alpha.id);
    await reasonInput.fill("다시 검토");
    await confirm.click();
    if (attempt === 1) {
      await expect(dialog.getByRole("alert")).toBeVisible();
      await expect(confirm).toBeDisabled();
      await expect(
        dialog.getByText(
          "서버가 키를 변경하지 않았음을 확인했습니다. 창을 닫고 최신 목록에서 다시 검토하세요.",
        ),
      ).toBeVisible();
      await dialog.getByRole("button", { name: "취소", exact: true }).click();
    }
    await expect(dialog).toBeHidden();
    expect(writes).toBe(attempt);
  }
  expect(gateway.saves).toEqual([]);
});

for (const width of [390, 1440]) {
  test(`관리자 키 검토 폐기 ${width}px 한글 상태·키보드·대비·취소 포커스를 확인한다`, async ({
    page,
    gateway,
  }, testInfo) => {
    await page.setViewportSize({ width, height: 900 });
    await page.emulateMedia({ colorScheme: width === 390 ? "dark" : "light", reducedMotion: "reduce" });
    await page.addInitScript({ path: "node_modules/axe-core/axe.min.js" });
    await page.route("**/admin/api-keys", async (route) => {
      if (route.request().method() !== "GET") return route.fallback();
      await route.fulfill({
        json: {
          revoke_review_supported: true,
          api_keys: [
            {
              ...alpha,
              revision: "a".repeat(64),
              created_at: "2026-12-01T03:04:05Z",
              created_by: "usr_public_admin",
              created_by_label: "공개 테스트 관리자 (public-admin@example.invalid)",
              created_via: "admin_console",
            },
            // An older server sends no issuer fields.
            { ...beta, expires_at: "2020-01-01T00:00:00Z" },
          ],
        },
      });
    });
    await login(page);
    const row = page.getByRole("row", { name: new RegExp(alpha.name) });
    await expect(row.getByText("개발자", { exact: true })).toBeVisible();
    await expect(page.getByRole("columnheader", { name: "발급자", exact: true })).toBeAttached();
    await expect(row.getByRole("link", { name: /발급자 공개 테스트 관리자/u })).toHaveAttribute(
      "href",
      "/app/access/users/accounts?account_id=usr_public_admin",
    );
    await expect(row.getByText("관리자 콘솔", { exact: true })).toBeAttached();
    await expect(
      page
        .getByRole("row", { name: new RegExp(beta.name) })
        .getByText("기록 없음")
        .first(),
    ).toBeAttached();
    await expect(
      page.getByRole("row", { name: new RegExp(beta.name) }).getByText("만료", { exact: true }),
    ).toBeVisible();
    const trigger = row.getByRole("button", { name: "폐기", exact: true });
    for (const button of await row.getByRole("button").all()) {
      const lines = await button.evaluate((element) => {
        const range = document.createRange();
        range.selectNodeContents(element);
        return range.getClientRects().length;
      });
      expect(lines).toBe(1);
    }
    await trigger.focus();
    await page.keyboard.press("Enter");
    const dialog = page.getByRole("dialog", { name: "API 키 폐기", exact: true });
    const confirm = dialog.getByRole("button", { name: "폐기", exact: true });
    await expect(confirm).toBeDisabled();
    await dialog.getByRole("textbox", { name: "확인 문구", exact: true }).fill(alpha.id);
    await expect(confirm).toBeDisabled();
    await dialog.getByRole("textbox", { name: "변경 사유", exact: true }).fill("공개 테스트 키 검토");
    await expect(confirm).toBeEnabled();
    await expect(dialog.getByRole("checkbox", { name: /완전 삭제/ })).toHaveCount(0);
    for (let i = 0; i < 8; i++) {
      await page.keyboard.press("Tab");
      await expect
        .poll(() => dialog.evaluate((element) => element.contains(document.activeElement)))
        .toBe(true);
    }
    expect(await axeViolations(page)).toEqual([]);
    const layout = await dialog.evaluate((element) => ({
      width: element.clientWidth,
      content: element.scrollWidth,
    }));
    expect(layout.content).toBeLessThanOrEqual(layout.width);
    await page.screenshot({ path: testInfo.outputPath(`admin-key-review-${width}.png`) });
    await dialog.getByRole("button", { name: "취소", exact: true }).click();
    await expect(dialog).toBeHidden();
    await expect(trigger).toBeFocused();
    expect(gateway.saves).toEqual([]);
  });
}

async function openForm(page: Page, keyName = alpha.name) {
  await scopeTrigger(page, keyName).click();
  const form = page.getByRole("dialog", { name: "API 키 권한 수정", exact: true });
  await expect(form).toBeVisible();
  return form;
}

type CloseMethod = "Escape" | "취소" | "외부 클릭" | "닫기 버튼";
async function closeForm(page: Page, form: Locator, method: CloseMethod) {
  if (method === "Escape") await page.keyboard.press("Escape");
  else if (method === "취소") await form.getByRole("button", { name: "취소", exact: true }).click();
  else if (method === "닫기 버튼") await form.getByRole("button", { name: "대화상자 닫기" }).click();
  else await page.mouse.click(8, 8);
}

async function clickTwice(button: Locator) {
  await expect(button).toBeEnabled();
  // Keep both clicks in one task to exercise the synchronous submission guard.
  await button.evaluate((element) => {
    (element as HTMLButtonElement).click();
    (element as HTMLButtonElement).click();
  });
}

async function expectNoStoredDraft(page: Page) {
  const stored = await page.evaluate(() =>
    [...Object.values(localStorage), ...Object.values(sessionStorage)].join("\n"),
  );
  for (const value of [alpha.name, beta.name, unknownScope, "chat:completion", "embeddings:create"])
    expect(stored).not.toContain(value);
}

async function axeViolations(page: Page) {
  return page.evaluate(async () => {
    const axe = (
      window as unknown as {
        axe: {
          run: (root: Document) => Promise<{
            violations: {
              id: string;
              impact: string | null;
              nodes: { target: string[]; failureSummary?: string }[];
            }[];
          }>;
        };
      }
    ).axe;
    return (await axe.run(document)).violations.map(({ id, impact, nodes }) => ({
      id,
      impact,
      nodes: nodes.map(({ target, failureSummary }) => ({ target, failureSummary })),
    }));
  });
}

for (const method of ["Escape", "취소", "외부 클릭", "닫기 버튼"] as const) {
  test(`권한 초안의 ${method}는 계속 편집과 명시적 폐기 후 같은 키 작업으로 포커스 복귀를 제공한다`, async ({
    page,
    gateway,
  }) => {
    await login(page);
    const form = await openForm(page);
    await expect(form.getByRole("checkbox", { name: /^대화 생성/u })).toBeVisible();
    await expect(form.getByRole("checkbox", { name: /^기타 권한/u })).toBeChecked();
    await scope(form, "chat:completion").check();
    await closeForm(page, form, method);
    await expect(guard(page)).toBeVisible();
    await expect(guard(page).getByRole("button", { name: "계속 편집" })).toBeFocused();
    await guard(page).getByRole("button", { name: "계속 편집" }).click();
    await expect(guard(page)).toBeHidden();
    for (const id of ["models:read", unknownScope, "chat:completion"])
      await expect(scope(form, id)).toBeChecked();
    await expect.poll(() => form.evaluate((element) => element.contains(document.activeElement))).toBe(true);
    await closeForm(page, form, method);
    await guard(page).getByRole("button", { name: "변경 버리기" }).click();
    await expect(form).toBeHidden();
    await expect(scopeTrigger(page)).toBeFocused();
    const reopened = await openForm(page);
    await expect(scope(reopened, "chat:completion")).not.toBeChecked();
    await expect(scope(reopened, "models:read")).toBeChecked();
    await expect(scope(reopened, unknownScope)).toBeChecked();
    expect(gateway.saves).toEqual([]);
    await expectNoStoredDraft(page);
  });
}

test("서버 권한 목록을 읽는 동안 제출을 차단하고 응답 후에도 편집 중인 초안을 유지한다", async ({
  page,
  gateway,
}) => {
  gateway.holdCatalogs();
  await login(page);
  const form = await openForm(page);
  await expect.poll(gateway.catalogReads).toBeGreaterThan(0);
  await expect(form.getByText("허용 권한 목록을 불러오는 중입니다.", { exact: true })).toBeVisible();
  await expect(form).toContainText("서버 허용 권한을 확인하기 전에는 저장할 수 없습니다.");
  await scope(form, "chat:completion").check();
  const save = form.getByRole("button", { name: "권한 저장", exact: true });
  await expect(save).toBeDisabled();
  await form.locator("form").evaluate((element) => (element as HTMLFormElement).requestSubmit());
  await expect(save).toBeDisabled();
  expect(gateway.saves).toEqual([]);
  await closeForm(page, form, "Escape");
  await guard(page).getByRole("button", { name: "계속 편집" }).click();
  for (const id of ["chat:completion", unknownScope, "models:read"])
    await expect(scope(form, id)).toBeChecked();
  gateway.releaseCatalogs();
  await expect(save).toBeEnabled();
  expect(gateway.saves).toEqual([]);
  for (const id of ["chat:completion", unknownScope, "models:read"])
    await expect(scope(form, id)).toBeChecked();
  await confirmEdit(form);
  await save.click();
  await expect(form).toBeHidden();
  expect(gateway.saves).toEqual([
    { id: alpha.id, body: { scopes: ["chat:completion", unknownScope, "models:read"], review } },
  ]);
});

test("서버 권한 목록 조회 실패는 요청 ID와 재시도를 제공하며 저장을 막고 초안을 유지한다", async ({
  page,
  gateway,
}) => {
  gateway.failCatalog();
  await login(page);
  const form = await openForm(page);
  await scope(form, "chat:completion").check();
  await expect(form.getByRole("alert")).toContainText("req-key-scope-catalog");
  const save = form.getByRole("button", { name: "권한 저장", exact: true });
  await expect(save).toBeDisabled();
  await form.locator("form").evaluate((element) => (element as HTMLFormElement).requestSubmit());
  expect(gateway.saves).toEqual([]);
  await closeForm(page, form, "Escape");
  await guard(page).getByRole("button", { name: "계속 편집" }).click();
  await expect(scope(form, "chat:completion")).toBeChecked();
  await expect(scope(form, unknownScope)).toBeChecked();
  const reads = gateway.catalogReads();
  gateway.succeedCatalog();
  await form.getByRole("button", { name: "다시 시도", exact: true }).click();
  await expect.poll(gateway.catalogReads).toBeGreaterThan(reads);
  await expect(save).toBeEnabled();
  await expect(form.getByText(/req-key-scope-catalog/u)).toBeHidden();
  for (const id of ["chat:completion", unknownScope, "models:read"])
    await expect(scope(form, id)).toBeChecked();
  expect(gateway.saves).toEqual([]);
  await confirmEdit(form);
  await save.click();
  await expect(form).toBeHidden();
  expect(gateway.saves).toEqual([
    { id: alpha.id, body: { scopes: ["chat:completion", unknownScope, "models:read"], review } },
  ]);
});

test("서버가 지원하지 않는 기존 권한은 자동 제거하지 않고 사용자가 명시적으로 해제해야 저장한다", async ({
  page,
  gateway,
}) => {
  gateway.replaceCatalog(knownScopes);
  await login(page);
  const form = await openForm(page);
  await expect.poll(gateway.catalogReads).toBeGreaterThan(0);
  await expect(
    form.getByText("서버가 지원하지 않는 권한이 선택되어 있습니다.", { exact: true }),
  ).toBeVisible();
  await expect(form).toContainText(
    "아래 권한을 임의로 제거하지 않았습니다. 확인 후 직접 해제해야 저장할 수 있습니다.",
  );
  await expect(scope(form, unknownScope)).toBeChecked();
  await expect(scope(form, unknownScope)).toBeEnabled();
  await scope(form, "chat:completion").check();
  const save = form.getByRole("button", { name: "권한 저장", exact: true });
  await expect(save).toBeDisabled();
  await form.locator("form").evaluate((element) => (element as HTMLFormElement).requestSubmit());
  expect(gateway.saves).toEqual([]);
  await closeForm(page, form, "Escape");
  await guard(page).getByRole("button", { name: "계속 편집" }).click();
  await expect(scope(form, unknownScope)).toBeChecked();
  await expect(scope(form, "chat:completion")).toBeChecked();
  await expect(save).toBeDisabled();
  await scope(form, unknownScope).uncheck();
  await expect(save).toBeEnabled();
  await scope(form, unknownScope).check();
  await expect(save).toBeDisabled();
  expect(gateway.saves).toEqual([]);
  await scope(form, unknownScope).uncheck();
  await confirmEdit(form);
  await save.click();
  await expect(form).toBeHidden();
  expect(gateway.saves).toEqual([
    { id: alpha.id, body: { scopes: ["chat:completion", "models:read"], review } },
  ]);
  await expect(scopeTrigger(page)).toBeFocused();
  const reopened = await openForm(page);
  await expect(scope(reopened, unknownScope)).toHaveCount(0);
  await expect(scope(reopened, "chat:completion")).toBeChecked();
  await expect(scope(reopened, "models:read")).toBeChecked();
});

test("변경하지 않거나 원복한 권한은 경고 없이 닫히며 전체 해제는 자동 상속이 아닌 빈 권한으로 전송된다", async ({
  page,
  gateway,
}) => {
  await login(page);
  const clean = await openForm(page);
  await closeForm(page, clean, "취소");
  await expect(clean).toBeHidden();
  await expect(guard(page)).toBeHidden();
  const reverted = await openForm(page);
  await scope(reverted, "chat:completion").check();
  await scope(reverted, "chat:completion").uncheck();
  await closeForm(page, reverted, "Escape");
  await expect(reverted).toBeHidden();
  await expect(guard(page)).toBeHidden();
  expect(gateway.saves).toEqual([]);

  await expect(page.getByRole("row", { name: new RegExp(emptyScopes.name) })).toContainText(
    "선택된 권한 없음",
  );
  await expect(page.getByRole("row", { name: new RegExp(emptyScopes.name) })).not.toContainText("상속");
  for (const key of [beta, emptyScopes]) {
    const form = await openForm(page, key.name);
    await expect(form).toContainText("역할 권한을 자동 상속하지 않습니다");
    await expect(form).toContainText("필요한 권한이 없는 호출이 거부됩니다");
    await expect(form).toContainText("키 사용을 중단하려면 별도의 ‘중지’ 작업");
    if (key === beta) await scope(form, "models:read").uncheck();
    await expect(form.locator('input[type="checkbox"]:checked')).toHaveCount(0);
    await expect(form).toContainText("현재 선택: 선택된 권한 없음");
    if (key === beta) {
      await confirmEdit(form);
      await form.getByRole("button", { name: "권한 저장", exact: true }).click();
    } else {
      await expect(form.getByRole("button", { name: "권한 저장", exact: true })).toBeDisabled();
      await closeForm(page, form, "취소");
    }
    await expect(form).toBeHidden();
    await expect(guard(page)).toBeHidden();
    await expect(scopeTrigger(page, key.name)).toBeFocused();
    const reopened = await openForm(page, key.name);
    await expect(reopened.locator('input[type="checkbox"]:checked')).toHaveCount(0);
    await closeForm(page, reopened, "취소");
    await expect(reopened).toBeHidden();
  }
  expect(gateway.saves).toEqual([{ id: beta.id, body: { scopes: [], review } }]);
});

test("목록이 갱신되고 행 순서가 바뀌어도 열린 키의 권한 스냅샷과 알 수 없는 권한을 보존한다", async ({
  page,
  gateway,
}) => {
  await page.clock.install();
  await login(page);
  await page.getByLabel("자동 새로고침 간격").selectOption("60");
  const form = await openForm(page);
  await scope(form, "chat:completion").check();
  await expect(form.getByRole("button", { name: "권한 저장", exact: true })).toBeEnabled();
  const reads = gateway.reads();
  const catalogReads = gateway.catalogReads();
  const newerAlpha = {
    ...alpha,
    name: "scope-refetched-alpha",
    scopes: ["embeddings:create"],
    revision: "b".repeat(64),
  };
  gateway.replaceKeys([beta, emptyScopes, newerAlpha]);
  gateway.replaceCatalog([
    ...knownScopes.filter((id) => id !== "admin:write"),
    unknownScope,
    "fixture:catalog:new-permission",
  ]);
  await page.clock.fastForward(60_100);
  await expect.poll(gateway.reads).toBeGreaterThan(reads);
  await expect.poll(gateway.catalogReads).toBeGreaterThan(catalogReads);
  await expect(form).toContainText(alpha.name);
  await expect(form).not.toContainText(newerAlpha.name);
  for (const id of ["models:read", unknownScope, "chat:completion"])
    await expect(scope(form, id)).toBeChecked();
  await expect(scope(form, "embeddings:create")).not.toBeChecked();
  await expect(form.getByRole("button", { name: "권한 저장", exact: true })).toBeDisabled();
  await form.locator("form").evaluate((element) => (element as HTMLFormElement).requestSubmit());
  expect(gateway.saves).toEqual([]);
  await closeForm(page, form, "취소");
  await guard(page).getByRole("button", { name: "변경 버리기" }).click();
  await expect(form).toBeHidden();
  await expect(scopeTrigger(page, newerAlpha.name)).toBeFocused();
  await expect(scopeTrigger(page, beta.name)).not.toBeFocused();
  const reopened = await openForm(page, newerAlpha.name);
  for (const id of ["models:read", unknownScope, "chat:completion"])
    await expect(scope(reopened, id)).not.toBeChecked();
  await expect(scope(reopened, "embeddings:create")).toBeChecked();
});

test("저장 실패는 요청 ID와 초안을 유지하고 결과가 불확실한 요청의 재전송을 막는다", async ({
  page,
  gateway,
}) => {
  await login(page);
  gateway.failSaves();
  const form = await openForm(page);
  await scope(form, "chat:completion").check();
  await confirmEdit(form);
  await form.getByRole("button", { name: "권한 저장", exact: true }).click();
  await expect(form.getByRole("alert")).toContainText("req-key-scope-draft");
  await expect(scope(form, "chat:completion")).toBeEnabled();
  await expect(scope(form, "chat:completion")).toBeChecked();
  await expect(scope(form, unknownScope)).toBeChecked();
  const first = structuredClone(gateway.saves);
  expect(first).toEqual([
    { id: alpha.id, body: { scopes: ["chat:completion", unknownScope, "models:read"], review } },
  ]);
  await scope(form, "chat:completion").uncheck();
  await scope(form, "embeddings:create").check();
  await closeForm(page, form, "Escape");
  await guard(page).getByRole("button", { name: "계속 편집" }).click();
  await expect(form.getByRole("alert")).toContainText("req-key-scope-draft");
  await expect(scope(form, "embeddings:create")).toBeChecked();
  expect(gateway.saves).toEqual(first);
  gateway.succeedSaves();
  await expect(form.getByRole("button", { name: "권한 저장", exact: true })).toBeDisabled();
  await form.locator("form").evaluate((element) => (element as HTMLFormElement).requestSubmit());
  expect(gateway.saves).toEqual(first);
});

test("저장 대기 중 체크박스와 취소를 잠그고 중복 제출과 모든 닫기 경로를 차단한다", async ({
  page,
  gateway,
}) => {
  await login(page);
  const form = await openForm(page);
  await scope(form, "chat:completion").check();
  gateway.holdSaves();
  await confirmEdit(form);
  await clickTwice(form.getByRole("button", { name: "권한 저장", exact: true }));
  await expect.poll(() => gateway.saves.length).toBe(1);
  const submitted = structuredClone(gateway.saves);
  expect(submitted).toEqual([
    { id: alpha.id, body: { scopes: ["chat:completion", unknownScope, "models:read"], review } },
  ]);
  for (const checkbox of await form.getByRole("checkbox").all()) await expect(checkbox).toBeDisabled();
  await expect(form.getByRole("button", { name: "취소", exact: true })).toBeDisabled();
  await expect(form.getByRole("button", { name: "저장 중", exact: true })).toBeDisabled();
  for (const method of ["Escape", "외부 클릭", "닫기 버튼"] as const) {
    await closeForm(page, form, method);
    await expect(form).toBeVisible();
    await expect(guard(page)).toBeHidden();
  }
  await form.locator("form").evaluate((element) => (element as HTMLFormElement).requestSubmit());
  await expect(scope(form, "chat:completion")).toBeChecked();
  await expect(scope(form, unknownScope)).toBeChecked();
  expect(gateway.saves).toEqual(submitted);
  gateway.releaseSaves();
  await expect(form).toBeHidden();
  await expect(guard(page)).toBeHidden();
  await expect(scopeTrigger(page)).toBeFocused();
  expect(gateway.saves).toEqual(submitted);
});

test("브라우저 뒤로가기를 취소하면 권한 초안을 유지하고 명시적 폐기하면 이전 화면으로 이동한다", async ({
  page,
  gateway,
}) => {
  await login(page);
  const menu = page.getByRole("complementary", { name: "주 메뉴" });
  await menu.getByRole("link", { name: /AI 공급자/u }).click();
  await expect(page).toHaveURL(/\/gateway\/providers$/u);
  await menu.getByRole("link", { name: /사용자와 팀/u }).click();
  await page.getByRole("tab", { name: "API 키", exact: true }).click();
  const form = await openForm(page);
  await scope(form, "chat:completion").check();
  await page.goBack();
  await expect(guard(page)).toBeVisible();
  await guard(page).getByRole("button", { name: "계속 편집" }).click();
  await expect(page).toHaveURL(/\/access\/users\?tab=keys$/u);
  await expect(scope(form, "chat:completion")).toBeChecked();
  await page.goBack();
  await guard(page).getByRole("button", { name: "변경 버리기" }).click();
  await expect(page).toHaveURL(/\/gateway\/providers$/u);
  await expect(form).toBeHidden();
  await expect(page.locator("#main-content")).toBeFocused();
  expect(gateway.saves).toEqual([]);
});

test("실제 새로고침의 beforeunload를 취소하면 권한 초안을 보존하고 폐기 후에는 경고하지 않는다", async ({
  page,
  gateway,
  browserName,
}) => {
  test.skip(browserName !== "chromium", "Native beforeunload is verified in desktop Chromium.");
  await login(page);
  const form = await openForm(page);
  await scope(form, "chat:completion").check();
  const dialogEvent = page.waitForEvent("dialog");
  await page.evaluate(() => {
    setTimeout(() => window.location.reload(), 0);
  });
  const dialog = await dialogEvent;
  expect(dialog.type()).toBe("beforeunload");
  await dialog.dismiss();
  await expect(scope(form, "chat:completion")).toBeChecked();
  await closeForm(page, form, "취소");
  await guard(page).getByRole("button", { name: "변경 버리기" }).click();
  let extraNativeDialogs = 0;
  page.on("dialog", async (event) => {
    extraNativeDialogs += 1;
    await event.dismiss();
  });
  await page.reload();
  await expect(scopeTrigger(page)).toBeVisible();
  expect(extraNativeDialogs).toBe(0);
  expect(gateway.saves).toEqual([]);
});

test("다른 탭의 로그아웃은 응답 대기 중에도 권한 초안과 폐기 확인을 지우고 재로그인에 복원하지 않는다", async ({
  page,
  context,
  gateway,
}) => {
  await login(page);
  const other = await context.newPage();
  await login(other);
  const form = await openForm(page);
  await scope(form, "chat:completion").check();
  await closeForm(page, form, "Escape");
  await expect(guard(page)).toBeVisible();
  gateway.holdLogouts();
  await other.getByLabel("사용자 메뉴").click();
  await other.getByRole("button", { name: "로그아웃", exact: true }).click();
  await expect.poll(gateway.logoutCount).toBe(1);
  await expect(page.getByRole("heading", { name: "관리자 로그인" })).toBeVisible();
  await expect(other.getByRole("heading", { name: "관리자 로그인" })).toBeVisible();
  await expect(form).toBeHidden();
  await expect(guard(page)).toBeHidden();
  expect(gateway.logoutResponseCount()).toBe(0);
  gateway.releaseLogouts();
  await expect.poll(gateway.logoutResponseCount).toBe(1);
  await signIn(page);
  const fresh = await openForm(page);
  await expect(scope(fresh, "chat:completion")).not.toBeChecked();
  await expect(scope(fresh, unknownScope)).toBeChecked();
  expect(gateway.saves).toEqual([]);
  await expectNoStoredDraft(page);
});

test("이전 세션의 늦은 저장 응답은 새 권한 초안을 닫거나 갱신하거나 성공 알림을 표시하지 않는다", async ({
  page,
  context,
  gateway,
}) => {
  await login(page);
  const other = await context.newPage();
  await login(other);
  const oldForm = await openForm(page);
  await scope(oldForm, "chat:completion").check();
  gateway.holdSaves();
  await confirmEdit(oldForm);
  const pendingRequest = page.waitForRequest(
    (response) =>
      new URL(response.url()).pathname === `/admin/api-keys/${alpha.id}` && response.method() === "PATCH",
  );
  await oldForm.getByRole("button", { name: "권한 저장", exact: true }).click();
  const retiredRequest = await pendingRequest;
  await expect.poll(() => gateway.saves.length).toBe(1);
  const submitted = structuredClone(gateway.saves);
  await other.getByLabel("사용자 메뉴").click();
  await other.getByRole("button", { name: "로그아웃", exact: true }).click();
  await expect(page.getByRole("heading", { name: "관리자 로그인" })).toBeVisible();
  await expect(guard(page)).toBeHidden();
  // Stay in the SPA so session retirement, rather than document navigation, aborts the request.
  await signIn(page);
  const fresh = await openForm(page);
  await expect(scope(fresh, "chat:completion")).not.toBeChecked();
  await scope(fresh, "embeddings:create").check();
  const freshReads = gateway.reads();
  gateway.releaseSaves();
  await expect.poll(() => retiredRequest.failure()?.errorText).toBe("net::ERR_ABORTED");
  await expect(fresh).toBeVisible();
  await expect(fresh).toContainText(alpha.name);
  await expect(scope(fresh, "embeddings:create")).toBeChecked();
  await expect(scope(fresh, "chat:completion")).not.toBeChecked();
  await page.keyboard.press("Escape");
  await expect(guard(page)).toBeVisible();
  await guard(page).getByRole("button", { name: "계속 편집" }).click();
  await expect(scope(fresh, "embeddings:create")).toBeChecked();
  await expect(fresh.getByRole("alert")).toHaveCount(0);
  await expect(page.locator('[data-sonner-toast][data-type="success"]')).toHaveCount(0);
  expect(gateway.reads()).toBe(freshReads);
  expect(gateway.saves).toEqual(submitted);
  await expectNoStoredDraft(page);
  await confirmEdit(fresh);
  await fresh.getByRole("button", { name: "권한 저장", exact: true }).click();
  await expect(fresh.getByRole("alert")).toBeVisible();
  await expect(fresh.getByRole("button", { name: "권한 저장", exact: true })).toBeDisabled();
  expect(gateway.saves).toEqual([
    ...submitted,
    { id: alpha.id, body: { scopes: ["embeddings:create", unknownScope, "models:read"], review } },
  ]);
});

test("390px 다크 화면에서 긴 기타 권한과 미저장 확인을 넘침이나 접근성 위반 없이 키보드로 조작한다", async ({
  page,
  gateway,
}, testInfo) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await page.emulateMedia({ colorScheme: "dark", reducedMotion: "reduce" });
  await page.addInitScript({ path: "node_modules/axe-core/axe.min.js" });
  await login(page);
  await expect(page.locator("html")).toHaveAttribute("data-theme", "dark");
  const form = await openForm(page);
  await expect(scope(form, unknownScope)).toBeChecked();
  await scope(form, "chat:completion").focus();
  await page.keyboard.press("Space");
  await expect(scope(form, "chat:completion")).toBeChecked();
  await expect(form.getByRole("button", { name: "권한 저장", exact: true })).toBeInViewport();
  const formLayout = await form.evaluate((element) => ({
    width: element.clientWidth,
    content: element.scrollWidth,
  }));
  expect(formLayout.content).toBeLessThanOrEqual(formLayout.width);
  expect(await axeViolations(page)).toEqual([]);
  await page.screenshot({ path: testInfo.outputPath("key-scope-mobile-dark.png") });
  await page.keyboard.press("Escape");
  const alert = guard(page);
  await expect(alert).toBeVisible();
  await expect(alert.getByRole("button", { name: "계속 편집" })).toBeFocused();
  await expect(alert.getByRole("button", { name: "변경 버리기" })).toBeInViewport();
  for (let index = 0; index < 5; index += 1) {
    await page.keyboard.press("Tab");
    await expect.poll(() => alert.evaluate((element) => element.contains(document.activeElement))).toBe(true);
  }
  const layout = await page.evaluate(() => ({
    width: window.innerWidth,
    document: document.documentElement.scrollWidth,
    body: document.body.scrollWidth,
  }));
  expect(layout.document).toBeLessThanOrEqual(layout.width);
  expect(layout.body).toBeLessThanOrEqual(layout.width);
  expect(await axeViolations(page)).toEqual([]);
  await page.screenshot({ path: testInfo.outputPath("key-scope-guard-mobile-dark.png") });
  await page.keyboard.press("Escape");
  await expect(alert).toBeHidden();
  await expect(scope(form, "chat:completion")).toBeChecked();
  await page.keyboard.press("Escape");
  await expect(alert.getByRole("button", { name: "계속 편집" })).toBeFocused();
  await page.keyboard.press("Tab");
  await expect(alert.getByRole("button", { name: "변경 버리기" })).toBeFocused();
  await page.keyboard.press("Enter");
  await expect(form).toBeHidden();
  await expect(scopeTrigger(page)).toBeFocused();
  expect(gateway.saves).toEqual([]);
});
