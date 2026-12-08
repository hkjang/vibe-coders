// Fills a fresh, disposable gateway with demo teams, people, keys, traffic, notices,
// inquiries and limits, so the guide captures show a lived-in console. Run it once
// against an empty database. Usage:
//   node seed.mjs <gatewayURL> <itsmCheckURL>
// Writes seed-state.json (the demo users' keys) next to this file for capture.mjs.
import { writeFileSync } from "node:fs";
import { fileURLToPath } from "node:url";

const base = process.argv[2] ?? "http://127.0.0.1:18789";
const itsm = process.argv[3] ?? "http://127.0.0.1:18790/api/sr/check";
const host = new URL(base).hostname;
if (!["127.0.0.1", "localhost", "::1"].includes(host)) {
  console.error(`${base} is not a loopback address; seed only a disposable local gateway.`);
  process.exit(2);
}

export const ADMIN = { email: "admin@example.com", password: "Guide-Admin-1234!" };
export const PEOPLE = [
  { email: "hong@example.com", name: "홍길동", role: "developer", team: "support" },
  { email: "kim@example.com", name: "김철수", role: "developer", team: "platform" },
  { email: "lee@example.com", name: "이영희", role: "developer", team: "data" },
  { email: "park@example.com", name: "박민수", role: "team_admin", team: "platform" },
  { email: "choi@example.com", name: "최지우", role: "viewer", team: "data" },
];
export const PASSWORD = "Guide-User-1234!";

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
  if (!response.ok && response.status !== 409) throw new Error(`${method} ${path} -> ${response.status} ${text.slice(0, 300)}`);
  return json;
}

const login = async (who) => (await api("POST", "/auth/login", null, who)).access_token;

async function configureITSM(admin) {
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
}

const MODELS = ["gpt-4.1-mini", "claude-sonnet-4", "gpt-4.1", "qwen-coder"];
const PROMPTS = [
  "main.go 의 에러 처리를 정리해줘",
  "이 SQL 쿼리에 인덱스를 추천해줘",
  "React 컴포넌트에 로딩 상태를 추가해줘",
  "테스트 케이스를 더 만들어줘",
  "이 함수의 시간 복잡도를 설명해줘",
  "README 설치 절을 다듬어줘",
  "고객 문의 내용을 세 줄로 요약해줘",
];
const TOOLS = ["roo-code", "cline", "cursor", "openai-sdk"];

async function chat(secret, model, session, tool, prompt) {
  const response = await fetch(base + "/v1/chat/completions", {
    method: "POST",
    headers: { Authorization: `Bearer ${secret}`, "Content-Type": "application/json", "X-Vibe-Session": session, "X-Vibe-Tool": tool },
    body: JSON.stringify({ model, messages: [{ role: "system", content: "You are a coding assistant." }, { role: "user", content: prompt }] }),
  });
  await response.arrayBuffer();
  return response.status;
}

async function main() {
  const admin = await login(ADMIN);
  for (const [id, name] of [["platform", "플랫폼팀"], ["support", "고객지원팀"], ["data", "데이터팀"]]) {
    await api("POST", "/admin/teams", admin, { id, name });
  }
  const users = {};
  for (const person of PEOPLE) {
    const created = await api("POST", "/admin/users", admin, { email: person.email, password: PASSWORD, name: person.name, role: person.role, team_id: person.team });
    users[person.email] = created.user?.id ?? created.id;
  }
  await configureITSM(admin);

  // Each developer issues keys the way the guide describes: SR number first.
  const keys = [];
  let sr = 120;
  for (const person of PEOPLE.filter((p) => p.role !== "viewer")) {
    const token = await login({ email: person.email, password: PASSWORD });
    const names = person.email.startsWith("hong") ? ["상담 요약 봇", "로컬 개발용"] : ["IDE 코딩 도우미"];
    for (const name of names) {
      sr += 1;
      const issued = await api("POST", "/me/keys", token, { name, sr_number: `SR-2026-000${sr}` });
      keys.push({ email: person.email, name, id: issued.api_key?.id, secret: issued.secret });
    }
  }

  // Traffic: several tools, models and sessions per person; a few concurrent at a time.
  const jobs = [];
  let n = 0;
  for (const key of keys) {
    const rounds = key.email.startsWith("hong") ? 14 : 9;
    for (let round = 0; round < rounds; round += 1) {
      const model = MODELS[(n + round) % MODELS.length];
      const session = `sess-${key.id?.slice(-6) ?? "x"}-${Math.floor(round / 4)}`;
      jobs.push(() => chat(key.secret, model, session, TOOLS[(n + Math.floor(round / 4)) % TOOLS.length], PROMPTS[(n + round) % PROMPTS.length]));
      n += 1;
    }
  }
  const statuses = {};
  for (let i = 0; i < jobs.length; i += 4) {
    const batch = await Promise.all(jobs.slice(i, i + 4).map((job) => job()));
    for (const status of batch) statuses[status] = (statuses[status] ?? 0) + 1;
  }
  console.log("traffic", statuses);

  // Notices, feedback and an answered inquiry.
  await api("POST", "/admin/notices", admin, {
    title: "새 모델 claude-sonnet-4 를 쓸 수 있습니다",
    body: "코드 리뷰와 긴 문서 요약에 강한 모델입니다. 플레이그라운드에서 먼저 시험해 보세요.",
    level: "info",
    pinned: true,
  });
  await api("POST", "/admin/notices", admin, {
    title: "12월 20일(토) 02:00~04:00 정기 점검",
    body: "점검 시간에는 AI API 호출이 잠시 실패할 수 있습니다. 재시도 로직이 있는 도구는 그대로 두셔도 됩니다.",
    level: "warning",
  });
  const hong = await login({ email: "hong@example.com", password: PASSWORD });
  await api("POST", "/me/feedback", hong, { kind: "feedback", category: "ui", subject: "사용량 화면이 보기 좋아요", message: "모델별 비용을 한눈에 볼 수 있어서 좋습니다.", rating: 5, page: "/app/console/usage" });
  const inquiry = await api("POST", "/me/feedback", hong, { kind: "inquiry", category: "key", subject: "월 토큰 한도 증설 문의", message: "상담 요약 봇의 월 토큰 한도를 1,000만으로 늘릴 수 있을까요? SR 은 새로 올리겠습니다." });
  const kim = await login({ email: "kim@example.com", password: PASSWORD });
  await api("POST", "/me/feedback", kim, { kind: "inquiry", category: "error", subject: "429 오류가 자주 납니다", message: "오후 3시쯤 IDE 에서 429 가 반복됩니다. 속도 제한 확인 부탁드립니다." });
  const inquiryId = inquiry.feedback?.id ?? inquiry.id;
  if (inquiryId) {
    await api("PATCH", `/admin/feedback/${inquiryId}`, admin, { status: "answered", reply: "새 SR 승인 후 키를 다시 발급하면 늘어난 한도가 적용됩니다. 승인되면 알려 주세요." });
  }

  // Per-person limits the user console's limit screens will show.
  for (const [email, monthly, daily, rpm] of [["hong@example.com", 50000, 3000, 30], ["kim@example.com", 30000, null, null]]) {
    const id = users[email];
    if (!id) continue;
    const target = await api("GET", `/admin/limits/users/${id}`, admin);
    const change = { revision: target.revision, monthly: { limit_krw: monthly }, note: "가이드 예시" };
    if (daily) change.daily = { limit_krw: daily };
    if (rpm) change.rpm = { mode: "value", value: rpm };
    await api("PUT", `/admin/limits/users/${id}`, admin, change);
  }

  const state = fileURLToPath(new URL("seed-state.json", import.meta.url));
  writeFileSync(state, JSON.stringify({ users, keys: keys.map(({ email, name, id }) => ({ email, name, id })) }, null, 2));
  console.log("seeded", Object.keys(users).length, "people,", keys.length, "keys");
}

main().catch((error) => {
  console.error(error);
  process.exit(1);
});
