import { useState } from "react";

import { useAuth } from "@/app/auth/AuthProvider";
import { srNumberShapeProblem } from "@/features/access/sr/sr-rules";
import { SrCheckResultCard } from "@/features/access/sr/SrCheckResultCard";
import type { ItsmSrTestResult } from "@/shared/api/domains/itsm-sr.schemas";
import { FormField } from "@/shared/components/form/FormField";
import { Button } from "@/shared/components/ui/Button";
import { InlineNotice } from "@/shared/components/ui/InlineNotice";
import { Input } from "@/shared/components/ui/Input";
import { KeyValueList } from "@/shared/components/ui/KeyValueList";
import { SectionCard } from "@/shared/components/ui/SectionCard";
import { containsPotentialSecret } from "@/shared/security/secrets";
import { formatNumber } from "@/shared/utils/format";

import {
  authKeyBody,
  configFromDraft,
  testProblems,
  type DraftErrors,
  type ItsmSrDraft,
} from "./itsm-sr-model";
import { itsmSrErrorMessage, type ItsmSrWrites } from "./use-itsm-sr";

/**
 * Calls the check URL once with an SR number and shows what the gateway would decide. An
 * unsaved draft is tested as it stands; nothing is saved and no key is issued.
 */
export function ItsmSrTestPanel({
  draft,
  dirty,
  errors,
  writes,
}: {
  draft: ItsmSrDraft;
  dirty: boolean;
  errors: DraftErrors;
  writes: ItsmSrWrites;
}): React.JSX.Element {
  const { credentialPrefixes } = useAuth();
  const [srNumber, setSrNumber] = useState("");
  const [inputError, setInputError] = useState<string>();
  const [result, setResult] = useState<ItsmSrTestResult>();
  const [failure, setFailure] = useState<string>();
  const problems = testProblems(draft, errors);
  const canWrite = writes.access.allowed;
  const pending = writes.test.isPending;
  const safe = (value: string) => (containsPotentialSecret(value, credentialPrefixes) ? "보호된 값" : value);

  const run = (): void => {
    const problem = srNumberShapeProblem(srNumber);
    setInputError(problem);
    if (problem || problems.length > 0 || !canWrite) return;
    setResult(undefined);
    setFailure(undefined);
    writes.test.mutate(
      {
        sr_number: srNumber.trim(),
        // The saved configuration is tested as saved; a draft travels with its new key.
        ...(dirty ? { config: configFromDraft(draft) } : {}),
        ...(draft.authKeyAction === "replace" ? authKeyBody(draft) : {}),
      },
      {
        onSuccess: setResult,
        onError: (error) => setFailure(itsmSrErrorMessage(error, "연결 테스트를 하지 못했습니다.")),
      },
    );
  };

  const preview = result?.response_preview ?? "";
  const previewHidden = preview !== "" && containsPotentialSecret(preview, credentialPrefixes);
  return (
    <SectionCard
      title="연결 테스트"
      description={
        dirty
          ? "저장하지 않은 지금 초안으로 확인 URL을 한 번 호출합니다. 설정을 저장하거나 키를 발급하지 않습니다."
          : "저장된 설정으로 확인 URL을 한 번 호출합니다. 설정을 저장하거나 키를 발급하지 않습니다."
      }
    >
      <div className="itsm-sr-stack">
        {!canWrite ? <InlineNotice tone="info">{writes.access.reason}</InlineNotice> : null}
        {canWrite && problems.length > 0 ? (
          <InlineNotice tone="warning" title="초안을 고쳐야 시험할 수 있습니다.">
            <ul className="itsm-sr-problems">
              {problems.slice(0, 5).map((problem) => (
                <li key={problem}>{problem}</li>
              ))}
            </ul>
          </InlineNotice>
        ) : null}
        <form
          className="itsm-sr-test-form"
          noValidate
          onSubmit={(event) => {
            event.preventDefault();
            run();
          }}
        >
          <FormField label="시험할 SR 번호" error={inputError}>
            {(control) => (
              <Input
                {...control}
                autoComplete="off"
                spellCheck={false}
                placeholder={draft.placeholder.trim() || "SR-2026-000123"}
                value={srNumber}
                onChange={(event) => {
                  setSrNumber(event.target.value);
                  setInputError(undefined);
                }}
              />
            )}
          </FormField>
          <Button type="submit" variant="primary" disabled={!canWrite || pending || problems.length > 0}>
            {pending ? "호출 중" : "연결 테스트"}
          </Button>
        </form>
        {failure ? (
          <InlineNotice tone="danger" title="연결 테스트 실패">
            {failure}
          </InlineNotice>
        ) : null}
        {result ? (
          <div className="itsm-sr-test-result" aria-label="연결 테스트 결과">
            <KeyValueList
              columns={3}
              items={[
                {
                  label: "HTTP 상태",
                  value: result.http_status > 0 ? String(result.http_status) : "응답 없음",
                },
                { label: "걸린 시간", value: `${formatNumber(result.latency_ms)}ms` },
                { label: "요청 주소", value: safe(result.request_url), mono: true },
              ]}
            />
            {result.detail ? (
              <p className="itsm-sr-help">
                <strong>게이트웨이 설명</strong> {safe(result.detail)}
              </p>
            ) : null}
            <SrCheckResultCard result={result} />
            {preview ? (
              <details className="itsm-sr-preview">
                <summary>응답 미리보기 (앞 4KB)</summary>
                {previewHidden ? (
                  <p className="itsm-sr-help">비밀값으로 보이는 내용이 있어 응답을 표시하지 않습니다.</p>
                ) : (
                  <pre className="mono">{preview}</pre>
                )}
              </details>
            ) : null}
          </div>
        ) : null}
      </div>
    </SectionCard>
  );
}
