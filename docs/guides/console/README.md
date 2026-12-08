# 차세대 콘솔 사용자·관리자 가이드 (PDF) 만들기

콘솔 로그인 화면과 프로필 메뉴의 **사용자 가이드**·**관리자 가이드**는 `web/public/guides/console-user-guide.pdf`,
`web/public/guides/console-admin-guide.pdf` 입니다(`/app/guides/…` 로 인증 없이 제공, 관리자 가이드는 프로필 메뉴에서
`admin:read` 가 있는 계정에만 보입니다). 이 폴더는 두 PDF 의 원본과 다시 만드는 스크립트입니다. 화면이 바뀌면 캡처부터 다시 만듭니다.
API 키 발급 가이드는 [../api-key-issuance](../api-key-issuance/README.md) 에 따로 있습니다.

| 파일 | 하는 일 |
| --- | --- |
| `user-guide.html` | 사용자 가이드 본문(A4) |
| `admin-guide.html` + `admin-part2.html` | 관리자 가이드 본문. 앞부분(1–5장)이 `<!-- include: admin-part2.html -->` 로 뒷부분(6–16장)을 불러옵니다 |
| `guide.css` | 두 가이드가 함께 쓰는 인쇄 스타일 |
| `mock_upstream.mjs` | 시연용 OpenAI 호환 업스트림(스트리밍 포함, 23번째 요청마다 503) |
| `seed.mjs` | 빈 게이트웨이에 팀 3·사람 5·키·트래픽·공지·문의·한도를 만듭니다 |
| `capture.mjs` | 사용자(홍길동)·관리자 화면을 1280×960, 2배로 찍습니다(비밀값은 가림) |
| `build.mjs` | 캡처를 자르고 줄여 JPEG 로 넣고, 번호 표시를 얹어 PDF 로 인쇄합니다 |

그림은 `<figure class="shot" data-shot="캡처이름" data-crop="x,y,w,h" data-marks="x,y;x,y">` 로 씁니다.
좌표는 캡처의 CSS 픽셀(가로 0–1280)이고, 자세한 규칙은 `build.mjs` 머리 주석에 있습니다.

## 순서

1. 글꼴: `fonts/` 에 나눔바른고딕(`NanumBarunGothic.ttf`, `NanumBarunGothicBold.ttf`)과 나눔고딕코딩(`NanumGothicCoding.ttf`)을
   둡니다(OFL, Ubuntu `fonts-nanum`·`fonts-nanum-coding`). 저장소에는 넣지 않습니다.
2. 콘솔을 빌드해 넣은 게이트웨이를 만듭니다: `web/` 에서 `corepack pnpm build`, `web/dist` 를 `internal/appui/dist` 로 복사,
   `go build -ldflags "-X vibe-coders/internal/proxy.AppVersion=<버전>" -o gateway ./cmd/gateway`.
3. 시연용 업스트림과 ITSM: `node mock_upstream.mjs 18791 &`, `python3 ../api-key-issuance/fake_itsm.py 18790 &`
4. 새 SQLite 로 게이트웨이를 띄웁니다(`TZ=Asia/Seoul`):
   `LISTEN_ADDR=127.0.0.1:18789 DB_DRIVER=sqlite DB_DSN=<빈 폴더>/gateway.db UPSTREAM_PROVIDER=openai UPSTREAM_BASE_URL=http://127.0.0.1:18791`
   `UPSTREAM_API_KEY=<임의> AUTH_ENABLED=true AUTH_JWT_SECRET=<임의> AUTH_ADMIN_BOOTSTRAP_EMAIL=admin@example.com`
   `AUTH_ADMIN_BOOTSTRAP_PASSWORD='Guide-Admin-1234!' ADMIN_TOKEN=<임의> GATEWAY_SECRET=<임의> UI_APP_ENABLED=true SELF_SERVICE_KEYS_ENABLED=true`
   그리고 `MODEL_PRICING_KRW_PER_1M` 에 gpt-4.1-mini·gpt-4.1·claude-sonnet-4·qwen-coder 단가.
5. `node seed.mjs http://127.0.0.1:18789 http://127.0.0.1:18790/api/sr/check` — 빈 데이터베이스에서 한 번만 실행합니다.
6. `node capture.mjs http://127.0.0.1:18789 shots` (세 번째 인자로 파일 이름 앞부분을 주면 그 캡처만 다시 찍습니다).
   첫 두 장(u02·u03)은 고정 공지 띠를 보여 주고, 그 뒤로는 공지를 닫고 찍으므로 처음부터 차례로 찍으세요.
7. `node build.mjs user-guide.html ../../../web/public/guides/console-user-guide.pdf <버전>`,
   `node build.mjs admin-guide.html ../../../web/public/guides/console-admin-guide.pdf <버전>`
8. 콘솔을 다시 빌드하면 새 PDF 가 들어갑니다. 쪽수·글꼴(나눔바른고딕이 박혀 있는지)·크기를 확인합니다.
