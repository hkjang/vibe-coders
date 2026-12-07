# API 키 발급 가이드 (PDF) 만들기

콘솔 로그인 화면과 프로필 메뉴의 **API 키 발급 가이드**는 `web/public/guides/api-key-issuance-guide.pdf` 입니다
(`/app/guides/api-key-issuance-guide.pdf` 로 인증 없이 제공). 이 폴더는 그 PDF 의 원본과 다시 만드는 스크립트입니다.
화면이 바뀌면 아래 순서로 캡처부터 다시 만듭니다.

| 파일 | 하는 일 |
| --- | --- |
| `guide.html` | 본문(A4). `{{SHOT_*}}`·`{{VERSION}}`·`{{DATE}}` 자리에 캡처와 값이 들어갑니다 |
| `fake_itsm.py` | 시연용 ITSM. `SR-2026-…` 은 승인, `SR-PEND-…` 은 결재 대기(거절), 그 밖은 없는 SR. 인증 `Bearer itsm-demo-token` |
| `capture.mjs` | 실제 게이트웨이에 정책·사용자를 만들고 화면 10장을 찍습니다(비밀값은 가림) |
| `compose.py` | 캡처를 잘라 `guide.built.html` 을 만듭니다 |
| `print.mjs` | Chromium 으로 PDF 를 인쇄합니다 |

## 순서

1. 글꼴: `fonts/` 에 나눔바른고딕(`NanumBarunGothic.ttf`, `NanumBarunGothicBold.ttf`)과 나눔고딕코딩(`NanumGothicCoding.ttf`)을
   둡니다(OFL, Ubuntu `fonts-nanum`·`fonts-nanum-coding` 의 `/usr/share/fonts/truetype/nanum/`). 저장소에는 넣지 않습니다.
2. 콘솔을 빌드해 넣은 게이트웨이를 새 SQLite 로 띄웁니다(`web/` 에서 `corepack pnpm build`, `web/dist` 를 `internal/appui/dist` 로 복사,
   `go build -ldflags "-X vibe-coders/internal/proxy.AppVersion=<버전>" ./cmd/gateway`).
   환경: `AUTH_ENABLED=true`, `SELF_SERVICE_KEYS_ENABLED=true`, `AUTH_ADMIN_BOOTSTRAP_EMAIL=admin@example.com`,
   `AUTH_ADMIN_BOOTSTRAP_PASSWORD='Guide-Admin-1234!'`, `LISTEN_ADDR=127.0.0.1:18689`, 그리고 `AUTH_JWT_SECRET`·`GATEWAY_SECRET` 임의 값.
3. `python3 fake_itsm.py 18690 &`
4. `node capture.mjs http://127.0.0.1:18689 shots http://127.0.0.1:18690/api/sr/check` — 빈 데이터베이스에서 한 번만 실행합니다
   (다시 찍으려면 DB 를 지우고 게이트웨이를 다시 띄웁니다).
5. `python3 compose.py <버전>` → `node print.mjs ../../../web/public/guides/api-key-issuance-guide.pdf`
6. 콘솔을 다시 빌드하면 새 PDF 가 들어갑니다. 쪽수(현재 12쪽)와 글꼴(`pdffonts` 등)을 확인합니다.
