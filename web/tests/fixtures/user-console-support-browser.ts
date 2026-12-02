import { expect, type Page, type Route } from "@playwright/test";
import type { UiBootstrapResponse } from "../../src/shared/api/generated";

// Browser fixture of the user console's playground, API keys, notices, feedback,
// inquiry and docs pages, and of the administrator's notice and inquiry screen.
// Everything is synthetic and held in memory; writes change what later reads return.

export const consoleVersion = "v0.86.187";

const userFeatures: ReadonlyArray<readonly [id: string, title: string, path: string]> = [
  ["my.dashboard", "대시보드", "/app/console"],
  ["my.playground", "플레이그라운드", "/app/console/playground"],
  ["my.keys", "API 키", "/app/console/keys"],
  ["my.usage", "사용량", "/app/console/usage"],
  ["my.logs", "로그", "/app/console/logs"],
  ["my.notices", "공지", "/app/console/notices"],
  ["my.feedback", "피드백", "/app/console/feedback"],
  ["my.contact", "문의하기", "/app/console/contact"],
  ["my.docs", "문서", "/app/console/docs"],
];

export interface FixtureNotice {
  id: string;
  title: string;
  body: string;
  level: string;
  pinned: boolean;
  link_url: string;
  link_label: string;
  starts_at: string;
  ends_at: string;
  audience_roles: string[];
  enabled: boolean;
  /** Per-user read mark of the signed-in fixture user. */
  read: boolean;
}

export interface FixtureFeedback {
  id: string;
  kind: string;
  category: string;
  subject: string;
  message: string;
  rating: number;
  page: string;
  status: string;
  reply: string;
  replied_at: string;
  created_at: string;
  user_id: string;
  user_email: string;
}

const sse = (chunks: readonly unknown[]): string =>
  chunks.map((chunk) => `data: ${typeof chunk === "string" ? chunk : JSON.stringify(chunk)}\n\n`).join("");

/** A complete `/v1/chat/completions` stream: tokens, the closing usage chunk, `[DONE]`. */
export function streamBody(tokens: readonly string[], usage = { prompt: 12, completion: 7 }): string {
  return sse([
    ...tokens.map((content) => ({ choices: [{ delta: { content } }] })),
    { choices: [{ delta: {}, finish_reason: "stop" }] },
    {
      choices: [],
      usage: {
        prompt_tokens: usage.prompt,
        completion_tokens: usage.completion,
        total_tokens: usage.prompt + usage.completion,
      },
    },
    "[DONE]",
  ]);
}

export async function installConsolePages(
  page: Page,
  options: { admin?: boolean; language?: "ko" | "en" } = {},
) {
  const admin = options.admin ?? false;
  const user = admin
    ? {
        id: "public-admin",
        name: "공개 관리자",
        email: "admin@example.invalid",
        role: "admin",
        roles: ["admin"],
        team_id: "",
        scopes: ["admin:read", "admin:write", "chat:completion"],
      }
    : {
        id: "public-person",
        name: "공개 사용자",
        email: "person@example.invalid",
        role: "developer",
        roles: ["developer"],
        team_id: "public-team",
        scopes: ["chat:completion"],
      };
  const feature = (id: string, title: string, path: string, permission = "") => ({
    feature_id: id,
    title,
    app_path: path,
    legacy_path: "/admin#/me",
    status: "preview" as const,
    risk_level: "low" as const,
    required_permission: permission,
    read_only: false,
    enabled_roles: [],
    rollout_percent: 100,
    fallback_enabled: false,
    minimum_api_version: consoleVersion,
    available: true,
  });
  const registry = [
    ...userFeatures.map(([id, title, path]) => feature(id, title, path)),
    ...(admin ? [feature("system.support", "공지·문의 관리", "/app/system/support", "admin:read")] : []),
  ];
  const bootstrap: UiBootstrapResponse = {
    backend_version: consoleVersion,
    ui_version: "public-user-console-fixture",
    api_version: "v1",
    ui: {
      enabled: true,
      default_entry: "/app/console",
      legacy_fallback: true,
      feedback_enabled: false,
      telemetry_enabled: false,
    },
    authentication: {
      enabled: false,
      authenticated: true,
      mode: "open",
      keycloak_enabled: false,
      allow_local_login: true,
      sso_login_url: "/auth/keycloak/login",
      credential_prefixes: ["corp_"],
    },
    user,
    roles: user.roles,
    permissions: user.scopes,
    capabilities: { raw_prompt_view: false },
    allowed_features: registry.map((entry) => entry.feature_id),
    migration_registry: registry,
    system_status: { status: "healthy" },
    legacy_route_map: {},
  };

  if (options.language) {
    await page.addInitScript((language) => {
      window.localStorage.setItem(
        "vibe.app.preferences.v1",
        JSON.stringify({ state: { language }, version: 0 }),
      );
    }, options.language);
  }

  const state = {
    canChat: true,
    blockReason: "",
    /** What the next stream request answers. `hang` never answers, as a slow model. */
    stream: {
      mode: "ok" as "ok" | "hang" | "no_key" | "rate_limited",
      tokens: ["안녕하세요! ", "무엇을 ", "도와드릴까요?"],
    },
    notices: [
      {
        id: "notice-pinned",
        title: "12월 5일 02시 정기 점검",
        body: "02:00부터 04:00까지 요청이 지연될 수 있습니다.\n긴급한 작업은 점검 전에 마쳐 주세요.",
        level: "warning",
        pinned: true,
        link_url: "/app/console/notices?notice=notice-pinned",
        link_label: "공지 보기",
        starts_at: "2030-01-02T00:00:00Z",
        ends_at: "",
        audience_roles: [],
        enabled: true,
        read: false,
      },
      {
        id: "notice-model",
        title: "새 모델 public-fast 추가",
        body: "플레이그라운드에서 바로 써 볼 수 있습니다.",
        level: "info",
        pinned: false,
        link_url: "",
        link_label: "",
        starts_at: "2030-01-01T00:00:00Z",
        ends_at: "",
        audience_roles: [],
        enabled: true,
        read: true,
      },
    ] as FixtureNotice[],
    feedback: [
      {
        id: "inquiry-1",
        kind: "inquiry",
        category: "key",
        subject: "키가 401 을 받습니다",
        message: "어제부터 노트북 키로 401 이 납니다.",
        rating: 0,
        page: "/app/console/keys",
        status: "open",
        reply: "",
        replied_at: "",
        created_at: "2030-01-02T00:00:00Z",
        user_id: "public-person",
        user_email: "person@example.invalid",
      },
    ] as FixtureFeedback[],
    feedbackStatus: 201,
  };
  const streams: { headers: Record<string, string>; body: Record<string, unknown> }[] = [];
  const writes: { method: string; path: string; body: unknown }[] = [];
  const unexpected: string[] = [];
  const errors: string[] = [];
  const hanging: Route[] = [];
  let sequence = 0;
  page.on("pageerror", (error) => errors.push(`${error.name}: ${error.message}`));

  const readerNotice = (notice: FixtureNotice) => ({
    id: notice.id,
    title: notice.title,
    body: notice.body,
    level: notice.level,
    pinned: notice.pinned,
    link_url: notice.link_url,
    link_label: notice.link_label,
    published_at: notice.starts_at || "2030-01-03T00:00:00Z",
    ends_at: notice.ends_at,
    read: notice.read,
  });
  const adminNotice = (notice: FixtureNotice) => {
    const { read: _read, ...stored } = notice;
    void _read;
    return {
      ...stored,
      created_at: "2030-01-01T00:00:00Z",
      updated_at: "2030-01-02T00:00:00Z",
      created_by: "admin@example.invalid",
    };
  };
  const ownFeedback = ({ user_id: _id, user_email: _email, ...row }: FixtureFeedback) => {
    void _id;
    void _email;
    return row;
  };

  await page.route("**/*", async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const path = url.pathname;
    const method = request.method();
    if (path.startsWith("/app/")) return route.continue();
    const json = (body: unknown, status = 200, headers: Record<string, string> = {}) =>
      route.fulfill({ json: body, status, headers });
    if (path === "/auth/me") return json({ authenticated: true, user });
    if (path === "/admin/ui-bootstrap") return json(bootstrap);
    if (path === "/health") return json({ status: "ok" });

    if (method === "GET") {
      if (path === "/me/playground/models") {
        if (!state.canChat)
          return json({
            can_chat: false,
            reason: state.blockReason,
            models: [],
            default_model: "",
            keys: [],
          });
        return json({
          can_chat: true,
          reason: "",
          default_model: "public-balanced",
          models: [
            {
              id: "public-balanced",
              provider: "공개 공급자",
              price: { input_krw_per_1m: 1500, output_krw_per_1m: 6000, cached_input_krw_per_1m: 150 },
              tags: ["추천"],
            },
            { id: "public-fast", provider: "공개 공급자", price: null, tags: [] },
          ],
          keys: [
            { key_id: "public-key-1", name: "노트북", prefix: "corp_ab" },
            { key_id: "public-key-2", name: "서버", prefix: "corp_cd" },
          ],
        });
      }
      if (path === "/me/notices") {
        const visible = state.notices.filter((notice) => notice.enabled).map(readerNotice);
        const limit = Number(url.searchParams.get("limit") ?? "20");
        return json({ rows: visible.slice(0, limit), unread: visible.filter((row) => !row.read).length });
      }
      if (path === "/me/feedback") {
        const kind = url.searchParams.get("kind");
        const mine = state.feedback.filter((row) => row.user_id === user.id && (!kind || row.kind === kind));
        const offset = Number(url.searchParams.get("offset") ?? "0");
        const limit = Number(url.searchParams.get("limit") ?? "20");
        return json({ rows: mine.slice(offset, offset + limit).map(ownFeedback), count: mine.length });
      }
      if (path === "/me/onboarding-pack")
        return json({
          client: url.searchParams.get("client") ?? "openai-sdk",
          base_url: "https://gateway.example/v1",
          mcp_url: "https://gateway.example/mcp/gateway",
          available_models: ["public-balanced", "public-fast"],
          recommended_models: ["public-balanced"],
          scopes: ["chat:completion"],
        });
      if (path === "/me/keys")
        return json({
          role: "developer",
          grantable_scopes: ["chat:completion", "models:read"],
          api_keys: [
            {
              id: "public-key-1",
              name: "노트북",
              status: "active",
              scopes: ["chat:completion"],
              user_id: user.id,
              expires_at: "",
              created_at: "2030-01-01T00:00:00Z",
            },
          ],
        });
      if (path === "/me/sessions")
        return json({
          current_session_id: "public-session",
          sessions: [{ id: "public-session", current: true }],
        });
      if (admin && path === "/admin/notices")
        return json({ rows: state.notices.map(adminNotice), count: state.notices.length });
      if (admin && path === "/admin/feedback/summary") {
        const counts = new Map<string, number>();
        for (const row of state.feedback) {
          const key = `${row.kind}|${row.status}`;
          counts.set(key, (counts.get(key) ?? 0) + 1);
        }
        return json({
          rows: [...counts].map(([key, count]) => ({
            kind: key.split("|")[0],
            status: key.split("|")[1],
            count,
          })),
          total: state.feedback.length,
        });
      }
      if (admin && path === "/admin/feedback") {
        const kind = url.searchParams.get("kind");
        const status = url.searchParams.get("status");
        const q = (url.searchParams.get("q") ?? "").toLowerCase();
        const matched = state.feedback.filter(
          (row) =>
            (!kind || row.kind === kind) &&
            (!status || row.status === status) &&
            (!q || `${row.subject} ${row.message} ${row.user_email}`.toLowerCase().includes(q)),
        );
        const offset = Number(url.searchParams.get("offset") ?? "0");
        const limit = Number(url.searchParams.get("limit") ?? "20");
        return json({ rows: matched.slice(offset, offset + limit), count: matched.length });
      }
    } else {
      const body: unknown = request.postDataJSON() ?? undefined;
      if (path === "/me/playground/stream") {
        streams.push({ headers: request.headers(), body: body as Record<string, unknown> });
        if (state.stream.mode === "no_key")
          return json(
            { error: { message: "you have no usable API key; issue one first", code: "playground_no_key" } },
            409,
          );
        if (state.stream.mode === "rate_limited")
          return json({ error: { message: "rate limit exceeded", code: "rate_limit_exceeded" } }, 429, {
            "Retry-After": "12",
          });
        if (state.stream.mode === "hang") {
          hanging.push(route);
          return;
        }
        return route.fulfill({
          status: 200,
          contentType: "text/event-stream",
          headers: {
            "X-Request-ID": `trace_playground_${String(streams.length)}`,
            "Cache-Control": "no-cache",
          },
          body: streamBody(state.stream.tokens),
        });
      }
      writes.push({ method, path, body });
      const noticeRead = /^\/me\/notices\/([^/]+)\/read$/u.exec(path);
      if (method === "POST" && noticeRead) {
        const target = state.notices.find((notice) => notice.id === decodeURIComponent(noticeRead[1] ?? ""));
        if (target) target.read = true;
        return json({ read: true });
      }
      if (method === "POST" && path === "/me/feedback") {
        if (state.feedbackStatus !== 201)
          return json(
            { error: { message: "too many submissions", code: "rate_limit_exceeded" } },
            state.feedbackStatus,
          );
        const input = body as Partial<FixtureFeedback>;
        const row: FixtureFeedback = {
          id: `feedback-${String(++sequence)}`,
          kind: input.kind ?? "feedback",
          category: input.category ?? "other",
          subject: input.subject ?? "",
          message: input.message ?? "",
          rating: input.rating ?? 0,
          page: input.page ?? "",
          status: "open",
          reply: "",
          replied_at: "",
          created_at: "2030-01-03T00:00:00Z",
          user_id: user.id,
          user_email: user.email,
        };
        state.feedback.unshift(row);
        return json(ownFeedback(row), 201);
      }
      if (admin && method === "POST" && path === "/admin/notices") {
        const created: FixtureNotice = {
          ...(body as Omit<FixtureNotice, "id" | "read">),
          id: `notice-${String(++sequence)}`,
          read: false,
        };
        state.notices.unshift(created);
        return json(adminNotice(created));
      }
      const noticeId = /^\/admin\/notices\/([^/]+)$/u.exec(path)?.[1];
      if (admin && noticeId) {
        const index = state.notices.findIndex((notice) => notice.id === decodeURIComponent(noticeId));
        const current = state.notices[index];
        if (!current) return json({ error: { message: "notice not found", code: "not_found" } }, 404);
        if (method === "DELETE") {
          state.notices.splice(index, 1);
          return json({ status: "deleted", id: current.id });
        }
        if (method === "PUT") {
          const next = { ...current, ...(body as Partial<FixtureNotice>) };
          state.notices[index] = next;
          return json(adminNotice(next));
        }
      }
      const feedbackId = /^\/admin\/feedback\/([^/]+)$/u.exec(path)?.[1];
      if (admin && method === "PATCH" && feedbackId) {
        const target = state.feedback.find((row) => row.id === decodeURIComponent(feedbackId));
        if (!target) return json({ error: { message: "not found", code: "not_found" } }, 404);
        const input = body as { status?: string; reply?: string };
        if (input.status) target.status = input.status;
        if (input.reply !== undefined) {
          target.reply = input.reply;
          target.replied_at = "2030-01-04T00:00:00Z";
        }
        return json({ ...target, replied_by: user.email });
      }
    }
    // Screens of other specs (the dashboard a link leads to) are not this fixture's.
    if (method === "GET" && path.startsWith("/me/"))
      return json({ error: { message: "not in fixture" } }, 404);
    unexpected.push(`${method} ${path}`);
    return json({ error: { message: "unexpected fixture request" } }, 500);
  });

  return {
    state,
    user,
    streams,
    writes,
    /** Lets go of streams left hanging; call before the test ends. */
    release: async () => {
      await Promise.all(hanging.splice(0).map((route) => route.abort().catch(() => undefined)));
    },
    check: () => {
      expect(unexpected).toEqual([]);
      expect(errors).toEqual([]);
    },
  };
}
