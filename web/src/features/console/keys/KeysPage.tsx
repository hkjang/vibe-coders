import { useContext, useSyncExternalStore } from "react";
import { Link } from "react-router";

import { useAuth } from "@/app/auth/AuthProvider";
import { OwnedMeKeysPanel } from "@/features/access/me/OwnedMeKeysPanel";
import { CodeSnippet, CopyTextButton } from "@/features/console/docs/CodeSnippet";
import { ConsoleReadBoundary } from "@/features/console/docs/ConsoleReadBoundary";
import { docExamples } from "@/features/console/docs/doc-examples";
import { useGatewayAddress } from "@/features/console/docs/use-gateway-address";
import { tokenStore } from "@/shared/auth/token-store";
import { PageHeader } from "@/shared/components/page/PageHeader";
import { Badge } from "@/shared/components/ui/Badge";
import { InlineNotice } from "@/shared/components/ui/InlineNotice";
import { SectionCard } from "@/shared/components/ui/SectionCard";
import { FeatureAccessContext } from "@/shared/feature-access/context";
import { useT } from "@/shared/i18n";
import "@/features/access/access.css";
import "@/features/access/me/me-console.css";
import "@/features/console/docs/docs.css";

const featureId = "my.keys";

/**
 * The user console's "API 키" page. Issuing, scoping, rotating and revoking are the
 * existing self-service panel of 내 홈, not a copy of it; this page adds the header
 * and a short "how to use a key" note.
 */
export function KeysPage(): React.JSX.Element {
  const t = useT();
  const auth = useAuth();
  const context = useContext(FeatureAccessContext);
  const epoch = useSyncExternalStore(tokenStore.subscribeSession, tokenStore.getSessionEpoch);
  const readable =
    ["authenticated", "legacy", "open"].includes(auth.mode) &&
    Boolean(auth.user?.id) &&
    context?.featureId === featureId &&
    context.permitted;
  // A new sign-in or a changed role starts the panel (and its drafts) afresh.
  const owner = JSON.stringify([
    epoch,
    auth.mode,
    auth.user?.id,
    auth.user?.role,
    auth.user?.roles,
    auth.user?.team_id,
    [...(auth.user?.scopes ?? [])].sort(),
    readable,
  ]);
  return (
    <div className="page-stack">
      <PageHeader
        showStatus={false}
        title={t("API 키", "API keys")}
        description={t(
          "내 키를 발급하고, 권한을 정하고, 교체하거나 폐기합니다. 비밀값은 발급할 때 한 번만 보여 줍니다.",
          "Issue your keys, choose their scopes, rotate or revoke them. A secret is shown once, when it is issued.",
        )}
        status="preview"
      />
      {readable ? (
        <ConsoleReadBoundary featureId={featureId} marker="console-keys-read">
          <OwnedMeKeysPanel key={owner} owner={owner} />
          <KeyUsage />
        </ConsoleReadBoundary>
      ) : (
        <InlineNotice tone="warning">
          {t(
            "현재 계정과 화면에서 내 키를 조회할 수 없습니다.",
            "Your keys cannot be read with this account on this screen.",
          )}
        </InlineNotice>
      )}
    </div>
  );
}

function KeyUsage(): React.JSX.Element {
  const t = useT();
  const address = useGatewayAddress();
  const examples = docExamples(address.baseUrl, address.exampleModel, t("안녕하세요!", "Hello!"));
  return (
    <SectionCard
      title={t("키 사용법", "Using a key")}
      description={t(
        "요청의 Authorization 헤더에 Bearer 로 키를 넣습니다. OpenAI 호환 SDK에서는 기본 주소와 키만 바꾸면 됩니다.",
        "Send the key as a Bearer token in the Authorization header. With an OpenAI-compatible SDK, change only the base URL and the key.",
      )}
      actions={
        <Link className="button button-secondary button-small" to="/console/docs">
          {t("문서 더 보기", "More in Docs")}
        </Link>
      }
    >
      <div className="console-key-usage">
        <div className="docs-address" aria-busy={address.isPending}>
          <span className="console-key-usage-label">{t("기본 주소", "Base URL")}</span>
          <code className="mono">{address.baseUrl}</code>
          <CopyTextButton label={t("기본 주소 복사", "Copy base URL")} value={address.baseUrl} />
          {address.isPending || address.confirmed ? null : (
            <Badge tone="warning">{t("미확인", "Unconfirmed")}</Badge>
          )}
        </div>
        {address.isError ? (
          <p className="console-key-usage-note">
            {t(
              "서버에서 주소를 확인하지 못해 지금 콘솔을 연 주소로 예제를 만들었습니다.",
              "The server did not confirm the address, so the example uses the one this console was opened at.",
            )}
          </p>
        ) : null}
        <CodeSnippet caption="bash" label={t("curl 예제", "curl example")} code={examples.curl} />
        <p className="console-key-usage-note">
          {t(
            "키를 코드나 저장소에 직접 넣지 말고 환경 변수나 비밀 저장소에 두세요.",
            "Keep keys in an environment variable or a secret store, not in code or a repository.",
          )}
        </p>
      </div>
    </SectionCard>
  );
}
