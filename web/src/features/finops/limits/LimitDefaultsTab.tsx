import { useState } from "react";

import { QueryNotice } from "@/features/access/access-ui";
import type { LimitDefaults } from "@/shared/api/domains/limits-admin";
import { FormField } from "@/shared/components/form/FormField";
import { LoadingState } from "@/shared/components/state/PageStates";
import { Badge } from "@/shared/components/ui/Badge";
import { Button } from "@/shared/components/ui/Button";
import { InlineNotice } from "@/shared/components/ui/InlineNotice";
import { Input } from "@/shared/components/ui/Input";
import { SectionCard } from "@/shared/components/ui/SectionCard";
import type { FeatureReadOwner } from "@/shared/hooks/use-feature-read-owner";
import { useDraftGuard } from "@/shared/unsaved/use-draft-guard";
import { formatNumber } from "@/shared/utils/format";

import { LimitMeter } from "./LimitCells";
import { describeRate, draftFromOwn, validateDraft, type LimitDraft } from "./limits-model";
import { conflictMessage, isLimitConflict, useLimitDefaults, type LimitWrites } from "./use-limits-admin";

interface DefaultsDraft {
  quotas: LimitDraft;
  rpm: string;
  tpm: string;
}

const sourceLabels: Record<string, string> = { admin: "관리자 설정", env: "환경 변수" };

function draftOf(data: LimitDefaults): DefaultsDraft {
  return {
    quotas: draftFromOwn(data.own),
    rpm: data.rate.key_rpm > 0 ? String(data.rate.key_rpm) : "",
    tpm: data.rate.key_tpm > 0 ? String(data.rate.key_tpm) : "",
  };
}

const int = (text: string): number => Number(text.replace(/[,\s]/gu, "")) || 0;
const validRate = (text: string): boolean => /^\d*$/u.test(text.replace(/[,\s]/gu, ""));

/** The global defaults every user and key inherits. */
export function LimitDefaultsTab({ owner, writes }: { owner: FeatureReadOwner; writes: LimitWrites }) {
  const defaults = useLimitDefaults(owner, true);
  const data = defaults.data;
  const [state, setState] = useState<{ revision: string; base: DefaultsDraft; draft: DefaultsDraft } | null>(
    null,
  );
  const [conflict, setConflict] = useState(false);
  const same = (a: DefaultsDraft, b: DefaultsDraft): boolean =>
    int(a.rpm) === int(b.rpm) &&
    int(a.tpm) === int(b.tpm) &&
    int(a.quotas.monthlyTokens) === int(b.quotas.monthlyTokens) &&
    Number(a.quotas.monthlyKrw || 0) === Number(b.quotas.monthlyKrw || 0) &&
    int(a.quotas.dailyTokens) === int(b.quotas.dailyTokens) &&
    Number(a.quotas.dailyKrw || 0) === Number(b.quotas.dailyKrw || 0);
  const dirty = state ? !same(state.draft, state.base) : false;
  if (data && (!state || (state.revision !== data.revision && !dirty))) {
    const base = draftOf(data);
    setState({ revision: data.revision, base, draft: base });
  }
  const guard = useDraftGuard({
    dirty,
    keepMounted: true,
    keepsDraftOnSamePage: true,
    onDiscard: () => {
      if (data) {
        const base = draftOf(data);
        setState({ revision: data.revision, base, draft: base });
      }
    },
  });
  const canWrite = writes.defaultsAccess.allowed;
  const errors = state ? validateDraft(state.draft.quotas, "user", new Set(["daily", "monthly"])) : {};
  const rpmError = state && !validRate(state.draft.rpm) ? "RPM은 0 이상의 정수여야 합니다." : undefined;
  const tpmError = state && !validRate(state.draft.tpm) ? "TPM은 0 이상의 정수여야 합니다." : undefined;
  const invalid = Object.keys(errors).length > 0 || Boolean(rpmError || tpmError);

  const save = (): void => {
    if (!state || !dirty || invalid || !canWrite) return;
    const { base, draft } = state;
    const quota = (tokens: string, krw: string) =>
      int(tokens) > 0 || Number(krw || 0) > 0
        ? { limit_tokens: int(tokens), limit_krw: Number(krw || 0) }
        : null;
    const body = {
      revision: state.revision,
      ...(int(draft.rpm) !== int(base.rpm) ? { key_rpm: int(draft.rpm) } : {}),
      ...(int(draft.tpm) !== int(base.tpm) ? { key_tpm: int(draft.tpm) } : {}),
      ...(draft.quotas.monthlyTokens !== base.quotas.monthlyTokens ||
      draft.quotas.monthlyKrw !== base.quotas.monthlyKrw
        ? { monthly: quota(draft.quotas.monthlyTokens, draft.quotas.monthlyKrw) }
        : {}),
      ...(draft.quotas.dailyTokens !== base.quotas.dailyTokens ||
      draft.quotas.dailyKrw !== base.quotas.dailyKrw
        ? { daily: quota(draft.quotas.dailyTokens, draft.quotas.dailyKrw) }
        : {}),
    };
    void guard.run(
      () => writes.saveDefaults.mutateAsync(body),
      (error) => setConflict(isLimitConflict(error)),
      (result) => {
        const next = draftOf(result);
        setState({ revision: result.revision, base: next, draft: next });
        setConflict(false);
      },
    );
  };

  if (defaults.isPending) return <LoadingState label="기본값을 불러오는 중입니다." />;
  if (!data || !state)
    return (
      <QueryNotice
        error={defaults.error}
        hasData={false}
        label="기본값"
        onRetry={() => void defaults.refetch()}
      />
    );
  const set = (patch: Partial<DefaultsDraft>): void =>
    setState({ ...state, draft: { ...state.draft, ...patch } });
  const setQuota = (patch: Partial<LimitDraft>): void => set({ quotas: { ...state.draft.quotas, ...patch } });
  const field = (
    label: string,
    value: string,
    onChange: (value: string) => void,
    error?: string,
    description?: string,
  ): React.JSX.Element => (
    <FormField label={label} error={error} description={description}>
      {(control) => (
        <Input
          {...control}
          inputMode="decimal"
          placeholder="없음"
          value={value}
          disabled={!canWrite || guard.pending}
          onChange={(event) => onChange(event.target.value)}
        />
      )}
    </FormField>
  );

  return (
    <>
      {defaults.isError ? (
        <QueryNotice error={defaults.error} hasData label="기본값" onRetry={() => void defaults.refetch()} />
      ) : null}
      <InlineNotice tone="info" title="상속 순서">
        속도 제한은 키 설정 → 사용자 설정 → 기본값 순서로 정해집니다. 지출 한도는 겹치면 모두 적용되어 가장
        먼저 닿는 한도에서 막힙니다. 지금 사용자 {formatNumber(data.users_without_override)}명이 자기 속도
        제한 설정 없이 이 기본값을 따릅니다 (사용자 설정 {formatNumber(data.overrides.users)}개, 키 설정{" "}
        {formatNumber(data.overrides.keys)}개).
      </InlineNotice>
      {canWrite ? null : (
        <InlineNotice tone="warning">{writes.defaultsAccess.reason ?? "읽기만 할 수 있습니다."}</InlineNotice>
      )}
      {conflict ? (
        <InlineNotice
          tone="warning"
          title="저장하지 못했습니다."
          actions={
            <Button
              size="small"
              onClick={() =>
                void defaults.refetch().then((result) => {
                  if (!result.data) return;
                  const next = draftOf(result.data);
                  setState({ revision: result.data.revision, base: next, draft: next });
                  setConflict(false);
                })
              }
            >
              최신 값 불러오기
            </Button>
          }
        >
          {conflictMessage}
        </InlineNotice>
      ) : null}
      <SectionCard
        title="기본 속도 제한"
        description="설정이 없는 모든 키에 적용되는 분당 한도입니다. 비우거나 0이면 끕니다."
      >
        <div className="limits-form-grid limits-form-grid-wide">
          {field(
            "키마다 RPM",
            state.draft.rpm,
            (rpm) => set({ rpm }),
            rpmError,
            `지금 ${describeRate(data.rate.key_rpm)} · ${sourceLabels[data.rate.key_rpm_source] ?? "기본값"}`,
          )}
          {field(
            "키마다 TPM",
            state.draft.tpm,
            (tpm) => set({ tpm }),
            tpmError,
            `지금 ${describeRate(data.rate.key_tpm)} · ${sourceLabels[data.rate.key_tpm_source] ?? "기본값"}`,
          )}
        </div>
        {data.reload_interval_seconds > 0 ? (
          <p className="limits-help">
            다른 게이트웨이 인스턴스에는 {formatNumber(data.reload_interval_seconds)}초 안에 반영됩니다.
          </p>
        ) : null}
      </SectionCard>
      <SectionCard
        title="전체 지출 한도"
        description="게이트웨이 전체 사용량에 거는 한도입니다. 모든 요청에 적용됩니다."
      >
        {data.quotas.length > 0 ? (
          <ul className="limits-quota-list">
            {data.quotas.map((quota) => (
              <li key={quota.id}>
                <LimitMeter quota={quota} />
                <Badge tone="muted">전체</Badge>
              </li>
            ))}
          </ul>
        ) : (
          <p className="limits-muted">전체 지출 한도가 없습니다.</p>
        )}
        <div className="limits-form-grid limits-form-grid-wide">
          {field(
            "월간 금액 (원)",
            state.draft.quotas.monthlyKrw,
            (monthlyKrw) => setQuota({ monthlyKrw }),
            errors.monthlyKrw,
          )}
          {field(
            "월간 토큰",
            state.draft.quotas.monthlyTokens,
            (monthlyTokens) => setQuota({ monthlyTokens }),
            errors.monthlyTokens,
          )}
          {field(
            "일간 금액 (원)",
            state.draft.quotas.dailyKrw,
            (dailyKrw) => setQuota({ dailyKrw }),
            errors.dailyKrw,
          )}
          {field(
            "일간 토큰",
            state.draft.quotas.dailyTokens,
            (dailyTokens) => setQuota({ dailyTokens }),
            errors.dailyTokens,
          )}
        </div>
      </SectionCard>
      <div className="limits-defaults-actions">
        <Button disabled={!dirty || guard.pending} onClick={() => guard.requestClose()}>
          되돌리기
        </Button>
        <Button variant="primary" disabled={!canWrite || !dirty || invalid || guard.pending} onClick={save}>
          {guard.pending ? "저장 중" : "기본값 저장"}
        </Button>
      </div>
    </>
  );
}
