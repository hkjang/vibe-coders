# 사용자 콘솔 설계 (v0.86.187)

관리자가 아닌 일반 사용자(`developer`, `team_manager`, `service_account` 등 `admin:read` 가 없는 역할)가
자기 사용 현황을 보고 스스로 관리하는 콘솔이다. 기존 `/app/me`(내 홈)는 유지하고, 그 위에 메뉴가 나뉜
콘솔을 더한다. 관리자에게도 같은 화면이 `내 콘솔` 그룹으로 보인다.

## 1. 원칙

- 기존 개인 API(`/me/*`)와 인증(`meUserID`: 세션 JWT 또는 소유자가 있는 프록시 키)을 재사용한다.
  새 조회도 같은 인증을 쓰고 관리자 스코프를 요구하지 않는다. 읽기 전용 조회가 소유자가 있는 키를 받는 것은
  의도된 것이다(소유자 자신의 메타데이터만 보인다). 그래서 비활성화된 사용자의 활성 키도 `/v1` 접근과 똑같이
  `/me` 읽기 접근을 유지한다(키를 폐기해야 끊긴다). 다른 키로 행동하는 플레이그라운드만 세션을 요구한다(3.6).
- 사용자는 **자기 키로 보낸 요청만** 본다(`request_logs.api_key_id` → `api_keys.user_id`). 다른 사용자의
  키·요청·문의는 어떤 매개변수로도 볼 수 없다(소유가 아니면 404).
- 요청 원문(프롬프트·응답)은 새로 노출하지 않는다. 로그는 메타데이터만.
- 조회는 사용자의 키 ID 목록과 기간으로 한정한다. 기간은 최대 90일, 목록은 서버 페이지네이션.
- 날짜 경계는 한도(쿼터)와 같은 `Asia/Seoul` 이다. 응답에 `timezone` 을 싣는다.
- 요청 처리 경로에 더하는 것은 키별 속도 제한 하나뿐이고, 기본값은 꺼짐(0)이다.
- 무거운 조회(`/me/usage`·`/me/capacity`·`/me/logs.csv`)는 사용자당 동시에 2개까지다. 넘으면 429 `console_busy`,
  `Retry-After: 1`(인스턴스별 계수, 진행 중인 요청 수만큼만 메모리를 쓴다).
- SQLite 와 PostgreSQL 둘 다 지원한다. 사용자가 쓴 글(피드백·문의)은 저장 전에 `audit.Redact` 로 가린다.

## 2. 화면과 기능 ID

모두 `RequiredPermission: ""`, `Status: "preview"`, `MinimumAPIVersion: "v0.86.187"`, 그룹 `내 콘솔`.

| 기능 ID | 제목 | 경로 | 내용 |
|---|---|---|---|
| `my.dashboard` | 대시보드 | `/app/console` | 최근 30일 요청·입력 토큰·출력 토큰·캐시 적중률, 시작하기 카드, 모델별 사용량 표 |
| `my.playground` | 플레이그라운드 | `/app/console/playground` | 내 키의 권한·한도 그대로 모델과 대화(스트리밍) |
| `my.keys` | API 키 | `/app/console/keys` | 기존 `OwnedMeKeysPanel` 재사용(발급·범위·교체·폐기) |
| `my.usage` | 사용량 | `/app/console/usage` | 일별·모델별·키별 요청과 토큰 |
| `my.cost` | 비용 | `/app/console/cost` | 일별·모델별 비용, 이전 기간 대비, 단가 |
| `my.capacity` | 용량 | `/app/console/capacity` | 모델별 응답 시간·처리 속도·상태, 시간대별 최대 분당 요청/토큰 |
| `my.logs` | 로그 | `/app/console/logs` | 내 요청 목록(기간·모델·상태·키 필터, 서버 페이지), 영수증, CSV |
| `my.spend_limits` | 지출 한도 | `/app/console/limits` | 나에게 적용되는 쿼터·예산과 사용량, 이번 달 지출과 예상 |
| `my.rate_limits` | 속도 제한 | `/app/console/rate-limits` | 분당 요청·토큰 한도, 요청 크기 제한, 관측된 최대치, 429 횟수 |
| `my.notices` | 공지 | `/app/console/notices` | 운영자 공지, 읽음 표시 |
| `my.feedback` | 피드백 | `/app/console/feedback` | 의견 보내기와 내가 보낸 의견 |
| `my.contact` | 문의하기 | `/app/console/contact` | 문의 접수, 답변 확인 |
| `my.docs` | 문서 | `/app/console/docs` | 빠른 시작(주소·예제), API 문서(`/swagger`)·가이드 링크 |
| `system.support` | 공지·문의 관리 | `/app/system/support` | (관리자, `admin:read`) 공지 작성, 피드백·문의 답변 |

셸:
- `admin:read` 가 없는 사용자는 **사용자 콘솔 사이드바**를 본다: 대시보드·플레이그라운드·API 키 / `분석`(사용량·비용·용량·로그) /
  `관리`(지출 한도·속도 제한) / 아래쪽 공지·피드백·문의하기·언어(KO/EN)·테마(밝게/어둡게)·문서 / 사용자 카드.
  기본 진입은 `/app/console`. 내 홈·팀 등 그 사용자에게 허용된 다른 화면은 `더 보기` 묶음으로 남긴다.
- 관리자는 기존 사이드바에 `내 콘솔` 그룹으로 같은 항목을 본다.
- 고정(pinned) 공지 가운데 최신 1건은 모든 사용자의 화면 맨 위 띠로 보인다(닫으면 읽음 처리).
- 언어: `ko`(기본)·`en`. 사용자 콘솔 화면과 셸에 적용한다. 나머지 관리자 화면은 한국어로 남는다(문서에 명시).

## 3. API 계약

공통: 인증 실패 401. `days` 는 1~90(기본 30). 오류 본문은 기존 `{error:{message,code}}` 형식.
금액은 KRW, 토큰은 정수. 알 수 없는 값은 `null`.

### 3.1 `GET /me/usage?days=&model=&key_id=`
```json
{
  "period": {"from":"2026-11-03","to":"2026-12-02","days":30,"timezone":"Asia/Seoul","prev_from":"…","prev_to":"…"},
  "has_keys": true,
  "totals":   {"requests":0,"errors":0,"input_tokens":0,"output_tokens":0,"cached_tokens":0,"reasoning_tokens":0,
               "total_tokens":0,"cost_krw":0,"cache_hit_rate":null,"avg_latency_ms":0},
  "previous": { "…같은 모양…" },
  "by_day":   [{"day":"2026-11-03","requests":0,"errors":0,"input_tokens":0,"output_tokens":0,"cached_tokens":0,"cost_krw":0}],
  "by_model": [{"model":"","provider":"","requests":0,"errors":0,"input_tokens":0,"output_tokens":0,"cached_tokens":0,
                "total_tokens":0,"cost_krw":0,"avg_latency_ms":0,"first_used_at":"","last_used_at":"",
                "price":{"input_krw_per_1m":0,"output_krw_per_1m":0,"cached_input_krw_per_1m":0}}],
  "by_key":   [{"key_id":"","name":"","prefix":"","requests":0,"total_tokens":0,"cost_krw":0,"last_used_at":""}],
  "by_day_model": [{"day":"","model":"","requests":0,"total_tokens":0,"cost_krw":0}]
}
```
- `cache_hit_rate` = `cached_tokens / input_tokens`(입력이 0이면 `null`). `by_day` 는 빈 날도 0으로 채운다.
- `by_day_model` 은 비용 상위 8개 모델과 나머지를 묶은 `기타`. `price` 는 단가를 모르면 `null`.
- `key_id` 가 내 키가 아니면 404 `key_not_found`.

### 3.2 `GET /me/logs?from=&to=&model=&status=&key_id=&q=&limit=&cursor=` , `GET /me/logs.csv`
```json
{"rows":[{"id":"","created_at":"","model":"","provider":"","endpoint":"","status_code":200,"stream":false,
          "latency_ms":0,"first_chunk_ms":0,"input_tokens":0,"output_tokens":0,"cached_tokens":0,"cost_krw":0,
          "key_id":"","key_name":"","error_code":"","route_reason":""}],
 "limit":50,"next_cursor":"","period":{"from":"","to":"","timezone":"Asia/Seoul"}}
```
- `status`: `ok`(2xx)·`error`(5xx와 업스트림 오류)·`blocked`(4xx: 정책·한도 차단). `q` 는 요청 ID 접두 일치.
- 키셋 페이지(`created_at`, `id` 내림차순), `limit` ≤ 200. 기본 기간은 최근 7일, 최대 90일.
- CSV 는 같은 필터, 최대 10,000행, `csvTextCell` 적용. 상세는 기존 `GET /me/requests/{id}/receipt`.

### 3.3 `GET /me/limits`
```json
{"timezone":"Asia/Seoul",
 "month":{"spent_krw":0,"projected_krw":0,"requests":0,"day_of_month":2,"days_in_month":31},
 "quotas":[{"id":"","scope":"global|team|api_key|ip","scope_label":"","period":"daily|monthly",
            "limit_tokens":0,"limit_krw":0,"used_tokens":0,"used_krw":0,"ratio":0,"resets_at":"","enforced":true}],
 "keys":[{"key_id":"","name":"","prefix":"","budget_limit_krw":0,"allowed_models":[],"denied_models":[],"expires_at":""}],
 "team_budgets":[{"team":"","monthly_krw":0,"spent_krw":0,"burn_ratio":0,"projected_krw":0,"exhaustion_date":""}],
 "blocked":{"last_30d":0,"recent":[{"created_at":"","model":"","reason":""}]}}
```
- `quotas` 는 호출자에게 실제로 적용되는 것만(전역, 내 팀, 내 키, 그리고 내 키가 최근 30일 안에 마지막으로 요청을 보낸
  IP 의 쿼터). IP 쿼터는 요청이 오는 주소에 적용되므로 보내기 전에는 알 수 없다. 마지막 주소가 같은 곳에서 보낼 다음 요청의
  기준이고, 사용량은 집행과 같이 그 주소의 전체 사용량이다. 최근 요청이 없거나 다른 곳에서 보내면 보이는 IP 쿼터와 실제로
  적용되는 것이 다를 수 있다. `ratio` 는 토큰·금액 비율 중 큰 쪽.
- `team_budgets` 는 내 팀 것만. 한도가 없으면 빈 배열이고 화면은 "설정된 한도 없음"을 보여 준다.

### 3.4 속도 제한
런타임 설정 `limits.key_rpm`·`limits.key_tpm`(환경 변수 `LIMITS_KEY_RPM`·`LIMITS_KEY_TPM`, 기본 0=제한 없음).
키 하나가 1분 동안 보낼 수 있는 요청 수와 토큰 수다. 넘으면 429 `rate_limit_exceeded` 와 `Retry-After`.
한도가 켜져 있는 동안 키로 인증된 `/v1` 모델 요청(POST)의 응답에 `x-ratelimit-limit-requests`·`x-ratelimit-remaining-requests`·
`x-ratelimit-reset-requests`(TPM 이 켜져 있으면 `-tokens` 짝도)를 싣고, 이때 업스트림이 보낸 `x-ratelimit-*` 헤더는
내려보내지 않는다(꺼져 있으면 업스트림 헤더가 그대로 지나간다). 키 없는 호출·`GET /v1/models`·관리자 채팅 테스트의 공용 식별자
(`anonymous`·`passthrough`·`admin_chat_test`)는 세지 않는다.
검사는 인증·쿼터 바로 다음, 요청을 스스로 응답하는 단계(에이전트 라우트·MCP 탐색 모델·캐시)보다 앞에서 한다.
토큰은 요청 본문으로 추정해 받고, 응답이 끝나면 실제 사용량으로 보정한다. 에이전트 라우트·MCP 탐색은 루프 전체(모든 모델 호출)의
합계 사용량으로 루프가 끝난 뒤 한 번 보정하고, 캐시에서 응답한 요청은 추정치가 그대로 남는다.
계수는 인스턴스 메모리(슬라이딩 윈도)라 여러 인스턴스면 인스턴스별이다.
꺼져 있으면(0) 요청 경로에서 맵 조회 없이 바로 통과한다.

`GET /me/rate-limits`
```json
{"limits":{"rpm":0,"tpm":0,"enabled":false},
 "request":{"max_request_bytes":0,"max_messages":0,"max_output_tokens":0},
 "keys":[{"key_id":"","name":"","prefix":"","current_rpm":0,"current_tpm":0}],
 "observed":{"window_hours":24,"peak_rpm":0,"peak_tpm":0,"peak_at":"",
             "by_hour":[{"hour":"2026-12-02T09:00:00+09:00","requests":0,"tokens":0,"peak_rpm":0,"peak_tpm":0}]},
 "throttled":{"last_24h":0,"last_7d":0}}
```

### 3.5 `GET /me/capacity?hours=24`(1~168)
```json
{"window_hours":24,
 "models":[{"model":"","provider":"","status":"healthy|degraded|down|unknown","requests":0,"error_rate":0,
            "p50_latency_ms":0,"p95_latency_ms":0,"p50_first_chunk_ms":0,"output_tokens_per_sec":null}],
 "by_hour":[{"hour":"","requests":0,"tokens":0,"errors":0,"peak_rpm":0,"peak_tpm":0}],
 "limits":{"rpm":0,"tpm":0,"enabled":false},
 "headroom":{"rpm_ratio":null,"tpm_ratio":null}}
```
- 내가 쓴 모델만. `status` 는 그 공급자의 회로 차단기·상태 점검 결과에서 온다(모르면 `unknown`).

### 3.6 플레이그라운드
- `GET /me/playground/models` → `{"can_chat":true,"reason":"","models":[{"id":"","provider":"","price":{…}|null,"tags":[]}],
  "default_model":"","keys":[{"key_id":"","name":"","prefix":""}]}`.
  `reason`: `no_key`(쓸 수 있는 내 키 없음)·`scope_missing`(`chat:completion` 없음).
- `POST /me/playground/stream` `{model, messages:[{role,content}], system?, temperature?, top_p?, max_tokens?, key_id?}`
  → `/v1/chat/completions` 스트림(SSE)을 그대로 중계. **호출자의 키 컨텍스트**(지정한 내 키, 없으면 가장 최근에 쓴 활성 키)로
  전체 파이프라인(쿼터·DLP·정책·속도 제한·로그)을 탄다. 그래서 사용량·비용·로그에 그대로 잡힌다.
  키가 없으면 409 `playground_no_key`, 스코프가 없으면 403, 내 키가 아니면 404. 메시지 ≤ 100개, 본문 ≤ 1 MiB.
  키 비밀값은 필요 없고 브라우저에 내려가지 않는다.
- 두 엔드포인트는 **로그인 세션(JWT)만** 받는다. 프록시 키로 부르면 403 `playground_session_required`.
  플레이그라운드는 서버가 소유자의 키 가운데 하나를 고르므로, 키를 받으면 좁은 키(스코프·모델 제한)가 소유자의 다른 키로
  대화할 수 있게 된다. API 클라이언트는 가진 키로 `/v1` 을 직접 부른다.

### 3.7 공지
- `GET /me/notices?limit=` → `{"rows":[{"id":"","title":"","body":"","level":"info|success|warning|critical","pinned":false,
  "link_url":"","link_label":"","published_at":"","ends_at":"","read":false}],"unread":0}` — 게시 기간 안이고 내 역할이 대상인 것만.
- `POST /me/notices/{id}/read` → `{"read":true}`.
- 관리자: `GET /admin/notices`, `POST /admin/notices`, `PUT /admin/notices/{id}`, `DELETE /admin/notices/{id}`.
  필드: `title`(≤120) `body`(≤4000, 일반 텍스트) `level` `pinned` `link_url`(`https://`·`http://`·`/app/` 로 시작) `link_label`
  `starts_at` `ends_at` `audience_roles`(빈 배열=모두) `enabled`. 변경은 `admin:write`, 감사 기록.
  공지는 전체 공지이므로 팀 범위 관리자(`team_admin`)는 `admin:write` 가 있어도 만들거나 바꾸거나 지울 수 없다(403 `notice_scope_denied`).

### 3.8 피드백·문의
- `POST /me/feedback` `{kind:"feedback"|"inquiry", category, subject?, message, rating?, page?}` → 201 행.
  `message` 1~4000자(저장 전 `audit.Redact`), `subject` ≤ 160, `rating` 1~5(피드백만), 사용자당 1시간 10건(넘으면 429;
  DB 에서 세므로 인스턴스와 무관하고, PostgreSQL 에서는 사용자별 advisory lock 으로 동시 제출도 정확히 센다).
  `category`: 피드백 `ui|quality|feature|other`, 문의 `account|key|billing|error|other`.
- `GET /me/feedback?kind=&limit=&offset=` → `{"rows":[{"id":"","kind":"","category":"","subject":"","message":"","rating":0,"page":"",
  "status":"open|in_progress|answered|closed","reply":"","replied_at":"","created_at":""}],"count":0}` — 내 것만.
- 관리자: `GET /admin/feedback?kind=&status=&q=&limit=&offset=`(작성자 이메일 포함), `PATCH /admin/feedback/{id}` `{status?, reply?}`
  (`reply` ≤ 4000). `GET /admin/feedback/summary` → 종류·상태별 건수.
- `team_admin` 은 다른 관리 화면과 같이 자기 팀으로 좁혀진다: 자기 팀(`user_team_memberships`) 사용자의 피드백·문의만 보고,
  요약도 그것만 세며, 그것에만 답한다(`PATCH` 는 `team_admin` 에게도 허용, 다른 팀 것은 404). 팀 범위가 없는 관리자 역할은 전체를 본다.
- Mattermost 알림에서 `inquiry` 범주를 고르면 새 문의를 알린다(범주와 가린 제목만, 본문은 보내지 않는다). 이 범주는 명시적으로
  골라야 켜진다: 알림 범주를 한 번도 저장하지 않은 설치에서도 기존 범주만 기본으로 켜지고 `inquiry` 는 꺼져 있다.
  제목은 백틱·줄바꿈을 지우고 80자로 줄여 인라인 코드 안에 넣는다(멘션·링크·이미지가 렌더되지 않는다).

## 4. 데이터

새 테이블 3개: `notices`, `notice_reads`(notice_id, user_id), `user_feedback`. 기존 테이블은 바꾸지 않는다.
사용량·로그·용량 조회는 `request_logs`·`token_usage` 를 사용자의 키 ID 와 `created_at` 범위로 읽는다
(`request_logs(api_key_id, created_at)` 색인 사용; 없으면 추가). 보존 정책 대상에 새 테이블을 넣는다(공지·문의는 요청 로그 보존 기간과 무관하게 유지).
사용자 삭제 시 정리할 `DeleteUserConsoleData`(문의·피드백·읽음 표시 삭제)는 있지만 지금은 호출하는 곳이 없다. 게이트웨이에는
계정 삭제가 없고 계정은 비활성화만 되기 때문이다. 계정 삭제나 운영자의 삭제 요청 처리 경로가 생기면 그곳에서 부른다.

## 5. 다국어

`web/src/shared/i18n/`: 사전(`ko`, `en`)과 `useT()`; 언어는 기존 환경설정 저장소에 `language` 로 저장하고 `<html lang>` 에 반영.
숫자·날짜·금액 표기는 언어를 따른다. 서버가 주는 기능 제목은 `featureId` 로 사전에서 찾아 바꾼다.

## 6. 관리자의 사용자 모드 (v0.86.188)

`admin:read` 가 있는 계정(읽기 전용 관리자·`team_admin` 포함)은 콘솔을 **사용자 모드**로 볼 수 있다. 역할을 하나 골라
그 역할의 사용자가 보는 셸(사용자 콘솔 사이드바, 첫 화면 `/app/console`, 경로·명령 팔레트·즐겨찾기·최근 화면)을 그대로 본다.
`admin:read` 가 없는 사용자에게는 이 기능이 보이지 않고, 그들의 화면은 바뀌지 않는다.

- **보기이지 대리 로그인이 아니다.** 요청은 계속 관리자 자신의 토큰으로 나간다. 그래서 사용자 콘솔 화면(`/me/*`)은
  관리자 **자신의** 키·사용량·로그를 보여 주고, 사용자 모드에서 하는 변경(예: API 키 만들기)도 관리자 자신의 계정에 적용된다.
  다른 사용자로 요청하지 않으며 서버의 권한 판단은 하나도 바뀌지 않는다. 모드 띠의 안내에 이 내용을 적는다.
- **전환.** 헤더의 `사용자 모드로 보기` 단추와 명령 팔레트의 같은 명령으로 들어가고, 모드 띠·헤더·팔레트의
  `관리자 모드로 돌아가기` 로 나온다. 사용자 콘솔 화면에서 들어가면 그 화면에 머물고, 다른 화면에서는 사용자 첫 화면으로 간다.
  나올 때는 주소를 유지하므로 안내 화면이 가리던 관리자 화면이 그대로 열린다.
- **모드 띠.** 사용자 모드인 동안 본문 맨 위에 늘 보이는 띠(정보 색)가 있다: `사용자 모드로 보는 중 · 역할 ▾ · 안내 · 관리자 모드로 돌아가기`.
  헤더 위에 붙어 스크롤해도 남고, 키보드로 모두 닿으며, 접힌 사이드바와 좁은 화면(390px)에서도 한 줄에 들어간다.
- **역할 미리보기.** 기본은 `developer`. 고를 수 있는 역할은 서버가 준다: 유효 스코프에 `admin:read` 가 없는 기본 역할
  (`developer`·`team_manager`·`service_account`)과 같은 조건의 사용자 정의 역할(이름순). `viewer` 는 이 게이트웨이에서
  `admin:read` 를 가지므로 목록에 없다.
- **저장.** 모드와 역할은 브라우저 환경설정(`viewMode`·`viewAsRole`)에 저장되어 새로고침 뒤에도 유지된다. 모드를 고른 계정
  (`viewModeAccount`)과 다른 계정이 로그인하면 관리자 모드로 돌아간다.
- **관리자 화면 주소.** 사용자 모드에서 관리자 화면 주소를 열면 그 화면 대신 `사용자 모드에서는 볼 수 없는 화면입니다 ·
  관리자 모드로 전환` 안내가 나온다. 클라이언트 쪽 가림일 뿐이고 관리자 API 는 그대로 쓸 수 있다.
- **기록.** UI 원격 측정(`/admin/ui-telemetry`)은 화면 방문과 Legacy 열기만 세고 모드 전환을 세는 형식이 없으므로, 전환은
  서버에 기록하지 않는다. 미리보기 조회도 감사 기록을 남기지 않는다(읽기일 뿐이다).

### 6.1 API: `GET /admin/ui-bootstrap?view_as_role=<role>`

- `admin:read` 가 있는 호출자만 쓸 수 있다. 없으면(익명 포함) 403 `view_as_forbidden` — 역할 이름을 검사하기 전에 거절하므로
  역할 존재 여부를 알아낼 수 없다. 모르는 역할, `admin:read` 가 있는 역할, 형식이 틀린 값(`^[a-z0-9_.-]{1,64}$` 밖)은
  400 `invalid_view_as_role`.
- 응답은 평소의 부트스트랩에 `preview` 하나를 더한 것이다. 호출자 자신의 `user`·`permissions`·`allowed_features`·
  `migration_registry` 와 토큰은 바뀌지 않는다.

```json
"preview": {
  "role": "developer", "role_label": "개발자",
  "scopes": ["chat:completion", "..."],
  "allowed_features": ["me.home", "my.dashboard", "..."],
  "migration_registry": [ /* MigrationFeature, 그 역할로 계산 */ ],
  "default_entry": "/app/console",
  "roles": [{"id": "developer", "label": "개발자"}, {"id": "team_manager", "label": "팀 매니저"}, "..."]
}
```

- 계산은 실제 사용자의 부트스트랩과 같다: 역할의 스코프는 토큰 발급과 같이 사용자 정의 역할을 먼저 보고 기본 역할 표로
  내려가며(`effectiveScopesForRole` 와 같은 순서), 기능별 상태·역할·점진 배포·Legacy 대체 규칙(`effectiveAppUIFeatures`)을
  그대로 쓴다. 단 점진 배포(rollout) 구간은 **관리자 자신의 ID** 로 계산한다. 그래서 일부만 켠 기능은 "이 관리자가 그 역할이었다면"
  보이는 결과이고, 그 역할의 모든 사용자가 같은 결과를 보지는 않는다.
- `default_entry` 는 웹과 같은 순서로 고른다: 설정된 첫 화면을 그 역할이 열 수 있으면 그것, 아니면 개요, 내 콘솔, 처음 열 수 있는 화면.
- 고를 수 있는 역할 목록은 같은 응답의 `preview.roles` 로 온다(따로 묻는 API 는 없다). 웹은 사용자 모드에 들어갈 때 기본 역할로
  한 번 묻고 그 목록을 역할 선택에 쓴다.

### 6.2 오래된 서버

`preview` 를 모르는 서버(v0.86.187 이하)는 `view_as_role` 을 무시하고 평소 부트스트랩을 준다. 웹은 그때도 사용자 모드를 열되
관리자 자신의 기능에서 `admin:*` 권한이 필요한 것만 빼서 보여 주고, 역할 선택을 끈 채 "역할 미리보기는 v0.86.188부터" 라고 알린다.
역할을 서버가 거절(400)하면 같은 방식으로 보여 주고 다른 역할을 고르게 한다.

