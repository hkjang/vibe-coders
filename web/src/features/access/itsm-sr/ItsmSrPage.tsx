import { useQueryClient } from "@tanstack/react-query";
import { RefreshCw, RotateCcw, Save } from "lucide-react";
import { useMemo, useState } from "react";

import { QueryNotice } from "@/features/access/access-ui";
import type { ItsmSrConfigResponse } from "@/shared/api/domains/itsm-sr.schemas";
import { StickySaveBar } from "@/shared/components/form/StickySaveBar";
import { PageHeader } from "@/shared/components/page/PageHeader";
import { LoadingState } from "@/shared/components/state/PageStates";
import { Button } from "@/shared/components/ui/Button";
import { InlineNotice } from "@/shared/components/ui/InlineNotice";
import { KeyValueList } from "@/shared/components/ui/KeyValueList";
import { useFeatureReadOwner } from "@/shared/hooks/use-feature-read-owner";
import { useDraftGuard } from "@/shared/unsaved/use-draft-guard";
import { formatDateTime } from "@/shared/utils/format";

import { ItsmSrFieldsEditor } from "./ItsmSrFieldsEditor";
import { AuthSection, RequiredSection, VerifySection } from "./ItsmSrSections";
import { ItsmSrTestPanel } from "./ItsmSrTestPanel";
import {
  authKeyBody,
  configFromDraft,
  draftFingerprint,
  draftFromConfig,
  validateDraft,
  type ItsmSrDraft,
} from "./itsm-sr-model";
import {
  conflictMessage,
  isConfigConflict,
  itsmSrErrorMessage,
  itsmSrFeatureId,
  itsmSrKeys,
  itsmSrMarker,
  useItsmSrConfig,
  useItsmSrWrites,
  type ItsmSrWrites,
} from "./use-itsm-sr";
import "@/features/access/access.css";
import "./itsm-sr.css";

/** The ITSM SR check of API key issuance (docs/ADMIN_GUIDE.md "ITSM SR 연동"). */
export function ItsmSrPage(): React.JSX.Element {
  const owner = useFeatureReadOwner(itsmSrFeatureId, itsmSrMarker);
  const config = useItsmSrConfig(owner);
  const writes = useItsmSrWrites();
  const queryClient = useQueryClient();

  return (
    <div className="page-stack itsm-sr-page">
      <PageHeader
        title="ITSM SR 연동"
        description="API 키를 발급할 때 ITSM 서비스 요청(SR) 번호를 받고, ITSM이 승인한 SR로만 키를 발급합니다. ITSM 응답의 값(활용 목적, 호출·토큰 한도, 활용 API 종류 등)을 키에 기록하고 한도·권한에 적용할 수 있습니다."
        status="preview"
        readOnly={!writes.access.allowed}
        actions={
          <Button
            disabled={!owner.readable || config.isFetching}
            onClick={() => void queryClient.invalidateQueries({ queryKey: itsmSrKeys.all })}
          >
            <RefreshCw aria-hidden="true" /> 새로고침
          </Button>
        }
      />
      {!owner.readable || owner.denied ? (
        <InlineNotice
          tone="warning"
          title="조회 권한을 확인하세요."
          actions={
            owner.readable ? (
              <Button size="small" onClick={owner.restart}>
                다시 조회
              </Button>
            ) : undefined
          }
        >
          이 화면을 보려면 admin:read 권한이 필요합니다. 권한이 거부되어 불러온 내용을 지웠습니다.
        </InlineNotice>
      ) : config.isPending ? (
        <LoadingState label="ITSM SR 설정을 불러오는 중입니다." />
      ) : config.data ? (
        <>
          {config.isError ? (
            <QueryNotice
              error={config.error}
              hasData
              label="ITSM SR 설정"
              onRetry={() => void config.refetch()}
            />
          ) : null}
          <ItsmSrEditor server={config.data} writes={writes} onReload={() => void config.refetch()} />
        </>
      ) : (
        <QueryNotice
          error={config.error}
          hasData={false}
          label="ITSM SR 설정"
          onRetry={() => void config.refetch()}
        />
      )}
    </div>
  );
}

function ItsmSrEditor({
  server,
  writes,
  onReload,
}: {
  server: ItsmSrConfigResponse;
  writes: ItsmSrWrites;
  onReload: () => void;
}): React.JSX.Element {
  // The edit starts from one version of the stored settings and is saved on top of it;
  // a newer save by someone else is a conflict (409), never a silent overwrite.
  const [draft, setDraft] = useState<ItsmSrDraft>(() => draftFromConfig(server.config));
  const [base, setBase] = useState(() => ({
    version: server.version,
    fingerprint: draftFingerprint(draftFromConfig(server.config)),
  }));
  const [adopted, setAdopted] = useState(() => `${server.version}:${JSON.stringify(server.config)}`);
  const [conflict, setConflict] = useState(false);
  const [saveError, setSaveError] = useState<string>();
  const dirty = draftFingerprint(draft) !== base.fingerprint;

  // Adopt a newer server copy while rendering when nothing unsaved would be lost.
  const serverKey = `${server.version}:${JSON.stringify(server.config)}`;
  if (serverKey !== adopted && !dirty) {
    const next = draftFromConfig(server.config);
    setAdopted(serverKey);
    setDraft(next);
    setBase({ version: server.version, fingerprint: draftFingerprint(next) });
  }
  const serverMoved = dirty && server.version !== base.version;

  const reset = (): void => {
    const next = draftFromConfig(server.config);
    setAdopted(serverKey);
    setDraft(next);
    setBase({ version: server.version, fingerprint: draftFingerprint(next) });
    setConflict(false);
    setSaveError(undefined);
  };
  const guard = useDraftGuard({
    dirty,
    keepMounted: true,
    keepsDraftOnSamePage: true,
    externalPending: writes.save.isPending,
    onDiscard: reset,
  });

  const errors = useMemo(() => validateDraft(draft), [draft]);
  const errorCount = Object.keys(errors).length;
  const canWrite = writes.access.allowed;
  const disabled = !canWrite || writes.save.isPending;
  const update = (patch: Partial<ItsmSrDraft>): void => setDraft((previous) => ({ ...previous, ...patch }));

  const save = (): void => {
    if (!dirty || errorCount > 0 || disabled) return;
    setConflict(false);
    setSaveError(undefined);
    writes.save.mutate(
      { config: configFromDraft(draft), expected_version: base.version, ...authKeyBody(draft) },
      {
        onSuccess: (result) => {
          // The new key leaves the browser with this draft: the next draft has none.
          const next = draftFromConfig(result.config);
          setAdopted(`${result.version}:${JSON.stringify(result.config)}`);
          setDraft(next);
          setBase({ version: result.version, fingerprint: draftFingerprint(next) });
        },
        onError: (error) => {
          if (isConfigConflict(error)) setConflict(true);
          else setSaveError(itsmSrErrorMessage(error, "ITSM SR 설정을 저장하지 못했습니다."));
        },
      },
    );
  };

  return (
    <>
      <KeyValueList
        columns={3}
        items={[
          {
            label: "적용 출처",
            value: server.source === "db" ? "관리자가 저장한 설정" : "기본값 (아직 저장하지 않음)",
          },
          { label: "설정 버전", value: server.version > 0 ? String(server.version) : "저장 전" },
          { label: "마지막 변경", value: server.updated_at ? formatDateTime(server.updated_at) : "—" },
          { label: "변경자", value: server.updated_by || "—" },
          {
            label: "지금 정책",
            value: server.config.required
              ? `SR 필수 (${server.config.routes.length}개 경로)`
              : "SR 선택 입력",
          },
          { label: "ITSM 확인", value: server.config.verify.enabled ? "켜짐" : "꺼짐" },
        ]}
      />
      {server.source !== "db" ? (
        <InlineNotice tone="info" title="아직 저장한 적이 없어 기본값으로 동작합니다.">
          기본값은 모든 발급 경로에서 SR 번호를 필수로 받고, ITSM에는 묻지 않고 형식만 확인합니다(환경 변수
          ITSM_SR_REQUIRED 로 필수 여부를 바꿀 수 있습니다).
        </InlineNotice>
      ) : null}
      {!canWrite ? (
        <InlineNotice tone="warning" title="읽기 전용입니다.">
          {writes.access.reason}
        </InlineNotice>
      ) : null}
      {conflict ? (
        <InlineNotice
          tone="warning"
          title="다른 관리자가 먼저 저장했습니다."
          actions={
            <Button
              size="small"
              onClick={() => {
                // Discarding is explicit here: the operator chose to load the newer version,
                // which is adopted when it arrives because nothing is unsaved any more.
                reset();
                onReload();
              }}
            >
              <RotateCcw aria-hidden="true" /> 최신 설정 불러오기
            </Button>
          }
        >
          {conflictMessage} 최신 설정을 불러오면 이 화면의 변경은 사라지니, 필요한 변경을 기억해 두고 다시
          적용하세요.
        </InlineNotice>
      ) : serverMoved ? (
        <InlineNotice tone="warning" title="서버의 설정이 바뀌었습니다.">
          편집을 시작한 뒤 다른 관리자가 버전 {server.version}을 저장했습니다. 지금 저장하면 충돌하니 변경을
          되돌리고 최신 설정에서 다시 편집하세요.
        </InlineNotice>
      ) : null}
      <form
        className="form-with-sticky-save-bar itsm-sr-form"
        noValidate
        onSubmit={(event) => {
          event.preventDefault();
          save();
        }}
      >
        <fieldset className="itsm-sr-fieldset-root" disabled={disabled} aria-label="ITSM SR 설정 입력 항목">
          <RequiredSection draft={draft} errors={errors} update={update} />
          <VerifySection draft={draft} errors={errors} update={update} />
          <AuthSection draft={draft} errors={errors} update={update} disabled={disabled} />
          <ItsmSrFieldsEditor
            fields={draft.fields}
            errors={errors}
            onChange={(fields) => update({ fields })}
          />
        </fieldset>
        {saveError ? (
          <p className="form-error" role="alert">
            {saveError}
          </p>
        ) : null}
        {canWrite ? (
          <StickySaveBar label="ITSM SR 설정 저장" dirty={dirty} pending={writes.save.isPending}>
            {dirty && errorCount > 0 ? (
              <span className="itsm-sr-save-hint">고칠 항목 {errorCount}개가 있어 저장할 수 없습니다.</span>
            ) : null}
            <span className="itsm-sr-help">
              {base.version > 0 ? `버전 ${base.version}` : "아직 저장된 적 없음"}
            </span>
            <Button disabled={!dirty || writes.save.isPending} onClick={() => guard.requestClose()}>
              <RotateCcw aria-hidden="true" /> 되돌리기
            </Button>
            <Button
              type="submit"
              variant="primary"
              disabled={!dirty || errorCount > 0 || writes.save.isPending}
            >
              <Save aria-hidden="true" /> {writes.save.isPending ? "저장 중" : "저장"}
            </Button>
          </StickySaveBar>
        ) : null}
      </form>
      <ItsmSrTestPanel draft={draft} dirty={dirty} errors={errors} writes={writes} />
    </>
  );
}
