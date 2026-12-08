import { ExternalLink } from "lucide-react";
import { useState } from "react";
import { Link } from "react-router";

import { PageHeader } from "@/shared/components/page/PageHeader";
import { Badge } from "@/shared/components/ui/Badge";
import { Button } from "@/shared/components/ui/Button";
import { InlineNotice } from "@/shared/components/ui/InlineNotice";
import { SectionCard } from "@/shared/components/ui/SectionCard";
import { TabPanel, Tabs, type TabItem } from "@/shared/components/ui/Tabs";
import { useT } from "@/shared/i18n";

import { CodeSnippet, CopyTextButton } from "./CodeSnippet";
import { ConsoleReadBoundary } from "./ConsoleReadBoundary";
import { docExamples, userGuideUrl } from "./doc-examples";
import { useGatewayAddress } from "./use-gateway-address";
import "./docs.css";

type ExampleId = "curl" | "python" | "node";

export function DocsPage(): React.JSX.Element {
  const t = useT();
  return (
    <div className="page-stack">
      <PageHeader
        showStatus={false}
        title={t("문서", "Docs")}
        description={t(
          "이 게이트웨이를 호출하는 주소와 예제, 알아 둘 헤더와 오류 코드를 모았습니다.",
          "The address and example calls for this gateway, plus the headers and error codes worth knowing.",
        )}
        status="preview"
      />
      <ConsoleReadBoundary featureId="my.docs" marker="console-docs-read">
        <DocsContent />
      </ConsoleReadBoundary>
    </div>
  );
}

function DocsContent(): React.JSX.Element {
  const t = useT();
  const address = useGatewayAddress();
  const [example, setExample] = useState<ExampleId>("curl");
  const examples = docExamples(address.baseUrl, address.exampleModel, t("안녕하세요!", "Hello!"));
  const exampleTabs: ReadonlyArray<TabItem<ExampleId>> = [
    { id: "curl", label: "curl" },
    { id: "python", label: "Python" },
    { id: "node", label: "Node.js" },
  ];
  const headers: ReadonlyArray<{ name: string; description: string }> = [
    {
      name: "X-Request-ID",
      description: t(
        "모든 응답에 담기는 요청 ID입니다. 로그 화면에서 찾거나 문의할 때 이 값을 알려 주세요.",
        "The request ID on every response. Use it to find the request in Logs or when you contact support.",
      ),
    },
    {
      name: "x-ratelimit-limit-requests",
      description: t(
        "키 하나가 1분 동안 보낼 수 있는 요청 수입니다.",
        "Requests one key may send per minute.",
      ),
    },
    {
      name: "x-ratelimit-remaining-requests",
      description: t("지금 1분 창에 남은 요청 수입니다.", "Requests left in the current one-minute window."),
    },
    {
      name: "x-ratelimit-reset-requests",
      description: t(
        "요청 한도가 다시 채워질 때까지 남은 시간입니다.",
        "Time until the request limit refills.",
      ),
    },
    {
      name: "x-ratelimit-*-tokens",
      description: t(
        "분당 토큰 한도가 켜져 있으면 같은 세 가지 값이 토큰 기준으로도 옵니다.",
        "The same three values counted in tokens, when a per-minute token limit is on.",
      ),
    },
    {
      name: "Retry-After",
      description: t(
        "429 응답에 담깁니다. 이 초만큼 기다린 뒤 다시 보내세요.",
        "Sent with a 429. Wait this many seconds before you retry.",
      ),
    },
  ];
  const errors: ReadonlyArray<{ status: string; code: string; meaning: string; action: string }> = [
    {
      status: "401",
      code: "invalid_api_key",
      meaning: t(
        "키가 없거나, 틀렸거나, 폐기·만료됐거나, 이 API 를 부를 권한이 키에 없습니다.",
        "The key is missing, wrong, revoked or expired, or it lacks the permission for this API.",
      ),
      action: t(
        "Authorization 헤더와 API 키 화면의 키 상태·권한을 확인하세요.",
        "Check the Authorization header, and the key's state and permissions on API keys.",
      ),
    },
    {
      status: "429",
      code: "rate_limit_exceeded",
      meaning: t(
        "분당 요청 또는 토큰 한도를 넘었습니다.",
        "The per-minute request or token limit was exceeded.",
      ),
      action: t("Retry-After 만큼 기다린 뒤 다시 보내세요.", "Wait for Retry-After, then send again."),
    },
    {
      status: "429",
      code: "token_limit_exceeded · krw_limit_exceeded",
      meaning: t(
        "기간(일·월) 쿼터나 예산을 다 썼습니다.",
        "The quota or budget of the period (day or month) is used up.",
      ),
      action: t(
        "지출 한도 화면에서 사용량을 확인하고 관리자에게 상향을 요청하세요.",
        "Check Spend limits and ask an administrator to raise the limit.",
      ),
    },
    {
      status: "403",
      code: "model_denied",
      meaning: t("이 키나 팀에 허용되지 않은 모델입니다.", "The model is not allowed for this key or team."),
      action: t(
        "응답의 message 를 읽고 허용된 모델로 바꾸세요. 필요하면 관리자에게 요청하세요.",
        "Read the message in the response and switch to an allowed model, or ask an administrator.",
      ),
    },
    {
      status: "400",
      code: "dlp_request_blocked",
      meaning: t(
        "요청 내용에서 민감정보가 발견되어 차단됐습니다.",
        "Sensitive data was found in the request, so it was blocked.",
      ),
      action: t("민감한 내용을 지우고 다시 보내세요.", "Remove the sensitive content and send again."),
    },
  ];
  return (
    <>
      {address.isError ? (
        <InlineNotice
          tone="warning"
          title={t("게이트웨이 주소를 확인하지 못했습니다.", "The gateway address could not be confirmed.")}
          actions={
            <Button size="small" onClick={address.retry}>
              {t("다시 시도", "Try again")}
            </Button>
          }
        >
          {t(
            "지금 콘솔을 연 주소로 예제를 만들었습니다. 실제 주소가 다르면 관리자에게 확인하세요.",
            "The examples use the address this console was opened at. Ask an administrator if yours differs.",
          )}
        </InlineNotice>
      ) : null}

      <SectionCard
        title={t("빠른 시작", "Quick start")}
        description={t(
          "OpenAI 호환 API입니다. 기존 SDK에서 주소와 키만 바꾸면 됩니다.",
          "The API is OpenAI-compatible: point an existing SDK at this address and key.",
        )}
      >
        <ol className="docs-steps">
          <li>
            <h3>{t("API 키 준비", "Get an API key")}</h3>
            <p>
              {t(
                "키는 발급할 때 한 번만 보여 줍니다. 안전한 곳에 보관하세요.",
                "A key is shown once, when it is issued. Keep it somewhere safe.",
              )}{" "}
              <Link to="/console/keys">{t("API 키 화면 열기", "Open API keys")}</Link>
            </p>
          </li>
          <li>
            <h3>{t("기본 주소(Base URL)", "Base URL")}</h3>
            <div className="docs-address" aria-busy={address.isPending}>
              <code className="mono">{address.baseUrl}</code>
              <CopyTextButton label={t("기본 주소 복사", "Copy base URL")} value={address.baseUrl} />
              {address.isPending ? (
                <Badge tone="muted">{t("확인 중", "Checking")}</Badge>
              ) : address.confirmed ? null : (
                <Badge tone="warning">{t("미확인", "Unconfirmed")}</Badge>
              )}
            </div>
          </li>
          <li>
            <h3>{t("첫 요청 보내기", "Send the first request")}</h3>
            <p>
              {t(
                "<YOUR_API_KEY> 자리에 내 키를 넣으세요. 모델 이름은 내 키에 허용된 것으로 바꿀 수 있습니다.",
                "Put your key in place of <YOUR_API_KEY>. Change the model to any your key may use.",
              )}
            </p>
            <Tabs
              ariaLabel={t("예제 언어", "Example language")}
              items={exampleTabs}
              value={example}
              onChange={setExample}
              panelIdPrefix="docs-example"
            />
            <TabPanel id={example} panelIdPrefix="docs-example">
              <CodeSnippet
                caption={example === "curl" ? "bash" : example === "python" ? "python" : "javascript"}
                label={
                  example === "curl"
                    ? t("curl 예제", "curl example")
                    : example === "python"
                      ? t("Python 예제", "Python example")
                      : t("Node.js 예제", "Node.js example")
                }
                code={examples[example]}
              />
            </TabPanel>
          </li>
        </ol>
      </SectionCard>

      <SectionCard
        title={t("모델 목록", "Models")}
        description={t(
          "내 키로 쓸 수 있는 모델은 API로 조회하거나 플레이그라운드에서 고를 수 있습니다.",
          "List the models your key may use through the API, or pick one in the playground.",
        )}
        actions={
          <Link className="button button-secondary button-small" to="/console/playground">
            {t("플레이그라운드에서 보기", "See them in the playground")}
          </Link>
        }
      >
        <CodeSnippet
          caption="bash"
          label={t("모델 목록 예제", "Model list example")}
          code={examples.models}
        />
      </SectionCard>

      <SectionCard
        title={t("알아 둘 응답 헤더", "Response headers worth knowing")}
        description={t(
          "한도 헤더는 속도 제한이 켜져 있을 때만 옵니다.",
          "The limit headers are sent only while rate limiting is on.",
        )}
      >
        <div className="docs-table-wrap">
          <table className="docs-table">
            <caption className="sr-only">{t("응답 헤더", "Response headers")}</caption>
            <thead>
              <tr>
                <th scope="col">{t("헤더", "Header")}</th>
                <th scope="col">{t("설명", "Meaning")}</th>
              </tr>
            </thead>
            <tbody>
              {headers.map((row) => (
                <tr key={row.name}>
                  <th scope="row" className="mono">
                    {row.name}
                  </th>
                  <td>{row.description}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </SectionCard>

      <SectionCard
        title={t("오류 코드", "Error codes")}
        description={t(
          '오류 본문은 {"error": {"message", "code"}} 형식입니다.',
          'Error bodies look like {"error": {"message", "code"}}.',
        )}
      >
        <div className="docs-table-wrap">
          <table className="docs-table">
            <caption className="sr-only">{t("오류 코드", "Error codes")}</caption>
            <thead>
              <tr>
                <th scope="col">{t("상태", "Status")}</th>
                <th scope="col">{t("코드", "Code")}</th>
                <th scope="col">{t("뜻", "Meaning")}</th>
                <th scope="col">{t("이렇게 하세요", "What to do")}</th>
              </tr>
            </thead>
            <tbody>
              {errors.map((row) => (
                <tr key={row.code}>
                  <td>
                    <Badge tone={row.status === "429" ? "warning" : "danger"}>{row.status}</Badge>
                  </td>
                  <th scope="row" className="mono">
                    {row.code}
                  </th>
                  <td>{row.meaning}</td>
                  <td>{row.action}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </SectionCard>

      <SectionCard title={t("더 보기", "More")}>
        <ul className="docs-links">
          <li>
            <a href="/swagger" target="_blank" rel="noopener noreferrer">
              {t("API 문서 (Swagger)", "API reference (Swagger)")}
              <ExternalLink aria-hidden="true" />
              <span className="sr-only">{t("새 탭에서 열림", "opens in a new tab")}</span>
            </a>
            <p>
              {t(
                "모든 엔드포인트와 요청·응답 형식을 이 게이트웨이에서 바로 봅니다.",
                "Every endpoint with its request and response format, served by this gateway.",
              )}
            </p>
          </li>
          <li>
            <a href="/openapi.json" target="_blank" rel="noopener noreferrer">
              OpenAPI JSON
              <ExternalLink aria-hidden="true" />
              <span className="sr-only">{t("새 탭에서 열림", "opens in a new tab")}</span>
            </a>
            <p>
              {t(
                "클라이언트 코드를 생성하거나 도구에 불러올 때 쓰는 명세 파일입니다.",
                "The specification file for generating clients or importing into tools.",
              )}
            </p>
          </li>
          <li>
            <a href={userGuideUrl} target="_blank" rel="noopener noreferrer">
              {t("사용자 가이드", "User guide")}
              <ExternalLink aria-hidden="true" />
              <span className="sr-only">{t("새 탭에서 열림", "opens in a new tab")}</span>
            </a>{" "}
            <Badge tone="muted">{t("외부 사이트", "External site")}</Badge>
            <p>
              {t(
                "인터넷에 있는 공개 문서입니다. 폐쇄망에서는 열리지 않을 수 있습니다.",
                "Public documentation on the internet. It may be unreachable from a closed network.",
              )}
            </p>
          </li>
        </ul>
      </SectionCard>
    </>
  );
}
