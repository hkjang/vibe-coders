import { lazy, Suspense, useMemo, useRef, useState } from "react";
import { useAuth } from "@/app/auth/AuthProvider";
import { keySrRecord, keySrSearchText, type SrRecord } from "@/features/access/sr/sr-model";
import { SrRecordViewLazy } from "@/features/access/sr/SrRecordViewLazy";

import { QueryNotice, UpdatedAt } from "@/features/access/access-ui";
import { ApiKeyScopesDialog } from "@/features/access/users/ApiKeyScopesDialog";
import { apiKeyColumns } from "@/features/access/users/api-key-columns";
import { accessKeys, useApiKeysQuery } from "@/features/access/users/use-access-admin";
import { useApiKeyScopeDraft } from "@/features/access/users/use-api-key-scope-draft";
import { useKeyRowFocus } from "./use-key-row-focus";
import { useKeyRevokeAttempts } from "./use-key-revoke-attempts";
import { keyEditError } from "./key-edit-error";
import { apiClient } from "@/shared/api/client";
import type { UpdateApiKeyBody } from "@/shared/api/domains/access";
import type { ApiKeyPublic } from "@/shared/api/domains/access.schemas";
import { withPathParams } from "@/shared/api/endpoint-factory";
import { endpoints } from "@/shared/api/endpoints";
import { AppError } from "@/shared/api/error";
import { tokenStore } from "@/shared/auth/token-store";
import { ApiKeyEditDialog } from "./ApiKeyEditDialog";
import { useAdminKeyLifetime } from "./use-admin-key-lifetime";
import { LoadingState } from "@/shared/components/state/PageStates";
import { Button } from "@/shared/components/ui/Button";
import { ApiKeyRevokeDialog, type KeyRevokeSubmission } from "./ApiKeyRevokeDialog";
import { CopyButton } from "@/shared/components/ui/CopyButton";
import { Dialog } from "@/shared/components/ui/Dialog";
import { InlineNotice } from "@/shared/components/ui/InlineNotice";
import { Input } from "@/shared/components/ui/Input";
import { SectionCard } from "@/shared/components/ui/SectionCard";
import { Select } from "@/shared/components/ui/Select";
import { ApiKeySummary } from "./ApiKeySummary";
import { keyLifecycle } from "../key-lifecycle";
import { keyIssueRoute, keyIssueRoutes, keyIssuerSearchText } from "../key-issuer";
import { useKeyExpiryClock } from "../use-key-expiry-clock";
import { Toolbar } from "@/shared/components/ui/Toolbar";
import { DataTable } from "@/shared/data-table/DataTable";
import { useMutationFeedback } from "@/shared/hooks/use-mutation-feedback";
import { containsPotentialSecret, secretSearchMessage } from "@/shared/security/secrets";
import { useFeatureMutationAccess } from "@/shared/feature-access/use-feature-mutation-access";

import { featureOwnedKey, type FeatureReadOwner } from "@/shared/hooks/use-feature-read-owner";

const access = endpoints.domains.access;
const routeId = "access.users";
const emptyKeys: ApiKeyPublic[] = [];
// The issue form and its ITSM SR tools load when an administrator opens them.
const ApiKeyCreateDialog = lazy(() =>
  import("./ApiKeyCreateDialog").then((module) => ({ default: module.ApiKeyCreateDialog })),
);

interface ApiKeysTabProps {
  owner: string;
  readOwner: FeatureReadOwner;
  canWrite: boolean;
  isSuperAdmin: boolean;
  writeDeniedReason: string;
}

export function OwnedApiKeysPanel({
  owner,
  readOwner,
  canWrite,
  isSuperAdmin,
  writeDeniedReason,
}: ApiKeysTabProps): React.JSX.Element {
  const writeAccess = useFeatureMutationAccess([routeId], canWrite, writeDeniedReason);
  const keys = useApiKeysQuery(true, owner, readOwner);
  const all = keys.data?.api_keys ?? emptyKeys;
  const now = useKeyExpiryClock(all);
  const { denied, ownsResult, assertCurrent } = useAdminKeyLifetime(
    keys.error,
    writeAccess.assertCurrent,
    readOwner.isCurrent,
  );
  const [search, setSearch] = useState("");
  const [searchError, setSearchError] = useState<string | undefined>();
  const [statusFilter, setStatusFilter] = useState("all");
  const [issueRouteFilter, setIssueRouteFilter] = useState("all");
  const [createOpen, setCreateOpen] = useState(false);
  const [editing, setEditing] = useState<ApiKeyPublic | undefined>();
  const {
    target: scopeTarget,
    open: openScopes,
    close: closeScopes,
    returnFocusRef: scopeReturnFocus,
    rememberTrigger: rememberScopeTrigger,
  } = useApiKeyScopeDraft();
  const [revoking, setRevoking] = useState<ApiKeyPublic | undefined>();
  const { attempts: revokeAttempts, record, reject } = useKeyRevokeAttempts(ownsResult, () => keys.refetch());
  const [issuedSecret, setIssuedSecret] = useState("");
  const [issuedSr, setIssuedSr] = useState<SrRecord | undefined>();
  const createTrigger = useRef<HTMLButtonElement>(null);
  const { returnFocusRef: rowTrigger, remember: rememberRowTrigger, bind: bindRowTrigger } = useKeyRowFocus();

  const auth = useAuth();
  const srPolicy = keys.data?.sr_policy ?? undefined;
  // The administrator token (or no authentication) issues on the `api` SR route.
  const adminToken = auth.mode === "legacy" || auth.mode === "open";

  const updateKey = useMutationFeedback({
    observation: "save",
    ownsResult,
    mutate: ({ id, body }: { id: string; body: UpdateApiKeyBody }) => {
      assertCurrent();
      return apiClient.request(withPathParams(access.apiKeys.update, { id }), {
        body,
        routeId,
        retryUnauthorized: false,
      });
    },
    invalidates: [accessKeys.apiKeys, accessKeys.users],
    successMessage: "API 키를 변경했습니다.",
    errorMessage: "API 키를 변경하지 못했습니다.",
    errorFormatter: keyEditError,
  });
  const revokeKey = useMutationFeedback({
    observation: "revoke",
    ownsResult,
    mutate: ({ id, hard, reason, expected_revision }: KeyRevokeSubmission) => {
      assertCurrent();
      return apiClient.request(withPathParams(access.apiKeys.revoke, { id }), {
        ...(hard ? { query: { hard: 1 } } : {}),
        body: { reason, expected_revision },
        routeId,
        retryUnauthorized: false,
      });
    },
    invalidates: [accessKeys.apiKeys, accessKeys.users],
    successMessage: "API 키를 폐기했습니다.",
  });

  const rows = useMemo(() => {
    const needle = search.trim().toLowerCase();
    return all.filter((row) => {
      if (statusFilter !== "all" && keyLifecycle(row, now).state !== statusFilter) return false;
      if (issueRouteFilter !== "all" && keyIssueRoute(row) !== issueRouteFilter) return false;
      if (!needle) return true;
      return [
        row.id,
        row.name,
        row.owner,
        row.team,
        row.role,
        keyIssuerSearchText(row),
        keySrSearchText(row),
      ].some((value) => value.toLowerCase().includes(needle));
    });
  }, [all, issueRouteFilter, now, search, statusFilter]);
  // A server that records SRs (v0.86.189+) sends `sr_status` on every key.
  const showSr = srPolicy !== undefined || all.some((row) => keySrRecord(row) !== undefined);

  if (denied)
    return (
      <InlineNotice tone="warning">
        키 조회 권한이 거부되어 데이터와 작업을 잠갔습니다. 다시 로그인하거나 화면을 다시 열어 권한을
        확인하세요.
      </InlineNotice>
    );
  if (keys.isPending && !keys.data) return <LoadingState label="API 키를 불러오는 중입니다." />;

  return (
    <div className="access-stack">
      {keys.isError ? (
        <QueryNotice
          error={keys.error}
          hasData={Boolean(keys.data)}
          label="API 키 목록"
          onRetry={() => void keys.refetch()}
        />
      ) : null}

      <ApiKeySummary rows={all} now={now} />

      <InlineNotice tone="info" title="비밀값은 발급 시 한 번만 표시됩니다.">
        서버는 키 목록에 비밀값을 포함하지 않습니다. 분실한 키는 폐기하고 새로 발급하세요.
      </InlineNotice>

      <SectionCard
        title="프록시 API 키"
        description="게이트웨이 호출에 쓰이는 키입니다. 허용 IP와 모델 제한은 발급할 때만 설정할 수 있습니다."
        actions={
          <Button
            ref={createTrigger}
            variant="primary"
            disabled={!writeAccess.allowed}
            title={writeAccess.reason}
            onClick={() => {
              setCreateOpen(true);
            }}
          >
            키 발급
          </Button>
        }
      >
        {!writeAccess.allowed ? <InlineNotice tone="info">{writeAccess.reason}</InlineNotice> : null}
        <Toolbar label="API 키 필터">
          <label className="access-toolbar-field">
            <span>검색</span>
            <Input
              value={search}
              aria-invalid={searchError ? true : undefined}
              aria-describedby={searchError ? "access-key-search-error" : undefined}
              placeholder={
                showSr ? "이름, 소유자, 발급자, 팀, 키 ID, SR 번호" : "이름, 소유자, 발급자, 팀, 키 ID"
              }
              onChange={(event) => {
                const next = event.target.value;
                if (containsPotentialSecret(next)) {
                  setSearchError(secretSearchMessage);
                  return;
                }
                setSearchError(undefined);
                setSearch(next);
              }}
            />
          </label>
          <label className="access-toolbar-field">
            <span>상태</span>
            <Select value={statusFilter} onChange={(event) => setStatusFilter(event.target.value)}>
              <option value="all">전체</option>
              <option value="active">사용</option>
              <option value="grace">교체 유예 중</option>
              <option value="expired">만료</option>
              <option value="grace-ended">유예 종료</option>
              <option value="invalid">만료 시각 확인 필요</option>
              <option value="disabled">중지</option>
              <option value="revoked">폐기</option>
            </Select>
          </label>
          <label className="access-toolbar-field">
            <span>발급 경로</span>
            <Select value={issueRouteFilter} onChange={(event) => setIssueRouteFilter(event.target.value)}>
              <option value="all">전체</option>
              {keyIssueRoutes.map((route) => (
                <option key={route.value} value={route.value}>
                  {route.label}
                </option>
              ))}
            </Select>
          </label>
        </Toolbar>
        {searchError ? (
          <p className="form-error" id="access-key-search-error" role="alert">
            {searchError}
          </p>
        ) : null}
        <DataTable
          caption="프록시 API 키 목록"
          columns={apiKeyColumns(
            (row, trigger) => {
              rememberRowTrigger(row.id, "edit", trigger);
              setEditing(row);
            },
            openScopes,
            (row, trigger) => {
              rememberRowTrigger(row.id, "revoke", trigger);
              setRevoking(row);
            },
            writeAccess.allowed,
            writeAccess.reason ?? writeDeniedReason,
            rememberScopeTrigger,
            revokeAttempts,
            now,
            bindRowTrigger,
            showSr,
          )}
          data={rows}
          getRowId={(row) => row.id}
          emptyMessage="조건에 맞는 API 키가 없습니다."
        />
        <UpdatedAt at={keys.dataUpdatedAt} />
      </SectionCard>

      {createOpen ? (
        <Suspense fallback={<p role="status">키 발급 창을 불러오는 중입니다.</p>}>
          <ApiKeyCreateDialog
            returnFocusRef={createTrigger}
            canWrite={writeAccess.allowed}
            writeReason={writeAccess.reason}
            srPolicy={srPolicy}
            adminToken={adminToken}
            assertCurrent={assertCurrent}
            ownsResult={ownsResult}
            onClose={() => setCreateOpen(false)}
            onIssued={(secret, sr) => {
              setIssuedSr(sr);
              setIssuedSecret(secret);
            }}
          />
        </Suspense>
      ) : null}

      {editing ? (
        <ApiKeyEditDialog
          key={editing.id}
          owner={owner}
          readOwner={readOwner}
          target={editing}
          canWrite={writeAccess.allowed}
          onOpenChange={(open) => {
            if (!open) setEditing(undefined);
          }}
          returnFocusRef={rowTrigger}
          onSubmit={(id, body) => updateKey.mutateAsync({ id, body })}
        />
      ) : null}

      {scopeTarget ? (
        <ApiKeyScopesDialog
          owner={owner}
          readOwner={readOwner}
          key={`${scopeTarget.row.id}:${scopeTarget.epoch}`}
          target={scopeTarget.row}
          onOpenChange={(open) => {
            if (!open) closeScopes();
          }}
          returnFocusRef={scopeReturnFocus}
          writeDisabled={!writeAccess.allowed}
          onSubmit={(id, scopes, review) => {
            if (scopeTarget.epoch !== tokenStore.getSessionEpoch()) {
              throw new AppError("인증 세션이 변경되어 이전 권한 초안을 취소했습니다.", { kind: "aborted" });
            }
            return updateKey.mutateAsync({ id, body: { scopes, review } });
          }}
        />
      ) : null}

      {revokeAttempts.size > 0 ? (
        <InlineNotice tone="warning">
          폐기를 요청한 키의 재전송을 막았습니다. 목록을 새로고침하고 감사 이력에서 처리 결과를 확인하세요.
        </InlineNotice>
      ) : null}
      {revoking ? (
        <ApiKeyRevokeDialog
          target={revoking}
          catalogKey={featureOwnedKey([...accessKeys.apiKeys, owner], readOwner)}
          returnFocusRef={rowTrigger}
          canWrite={writeAccess.allowed}
          reason={writeAccess.reason}
          isSuperAdmin={isSuperAdmin}
          onClose={() => setRevoking(undefined)}
          onAttempt={record}
          onRejected={reject}
          onSubmit={(input) => revokeKey.mutateAsync(input)}
        />
      ) : null}

      <Dialog
        open={issuedSecret !== ""}
        onOpenChange={(open) => {
          if (!open) {
            setIssuedSecret("");
            setIssuedSr(undefined);
          }
        }}
        returnFocusRef={createTrigger}
        title="발급된 비밀값"
        description="이 값은 지금 한 번만 표시됩니다. 안전한 곳에 보관하세요."
        footer={
          <Button
            variant="primary"
            onClick={() => {
              setIssuedSecret("");
              setIssuedSr(undefined);
            }}
          >
            확인했습니다
          </Button>
        }
      >
        <div className="access-secret">
          <code>{issuedSecret}</code>
          <CopyButton value={issuedSecret} label="비밀값 복사" />
        </div>
        {issuedSr ? (
          <section className="sr-issued" aria-label="이 키의 ITSM SR">
            <strong>ITSM SR</strong>
            <SrRecordViewLazy record={issuedSr} />
          </section>
        ) : null}
      </Dialog>
    </div>
  );
}
