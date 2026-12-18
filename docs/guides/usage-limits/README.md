# 사용 한도 가이드 (PDF) 만들기

콘솔 로그인 화면과 프로필 메뉴의 **사용 한도 가이드**는 `web/public/guides/usage-limits-guide.pdf` 입니다
(`/app/guides/usage-limits-guide.pdf` 로 인증 없이 제공). RPM·TPM, 일간·월간 지출 한도, 요청 한 건의 상한,
거부 응답과 재시도(재시도 대기), 한도 관리·실시간 사용량·키 일시정지, 설정값과 권장 기본값을 다룹니다.
화면 캡처 없이 본문과 표로만 되어 있어, 서버 동작이 바뀌면 `guide.html` 만 고쳐 다시 인쇄합니다.

| 파일 | 하는 일 |
| --- | --- |
| `guide.html` | 본문(A4, 10장). `{{VERSION}}`·`{{DATE}}` 자리에 값이 들어갑니다 |
| `guide.css` | 인쇄 스타일(`../console/guide.css` 사본) |
| `print.mjs` | Chromium 으로 PDF 를 인쇄합니다. 글꼴이 하나라도 안 읽히면 멈춥니다 |

## 순서

1. 글꼴: `fonts/` 에 나눔바른고딕(`NanumBarunGothic.ttf`, `NanumBarunGothicBold.ttf`)과 나눔고딕코딩(`NanumGothicCoding.ttf`)을
   둡니다(OFL, Ubuntu `fonts-nanum`·`fonts-nanum-coding` 의 `/usr/share/fonts/truetype/nanum/`). 저장소에는 넣지 않습니다.
2. `web/` 의 의존성이 설치되어 있어야 합니다(`corepack pnpm install`, Playwright Chromium).
3. `node print.mjs ../../../web/public/guides/usage-limits-guide.pdf <버전> [날짜]`
4. 쪽수(현재 11쪽)와 장이 쪽을 넘치지 않는지 확인합니다. 콘솔을 다시 빌드하면 새 PDF 가 들어갑니다.

본문의 사실(기본값, 오류 코드, 헤더)은 `internal/config/config.go`, `internal/proxy/rate_limiter.go`,
`internal/proxy/pipeline.go`, `internal/proxy/limits.go`, `internal/proxy/retry_gate.go` 와
[관리자 가이드](../../ADMIN_GUIDE.md) 5.1절·7장을 기준으로 씁니다. 그쪽이 바뀌면 함께 고칩니다.
