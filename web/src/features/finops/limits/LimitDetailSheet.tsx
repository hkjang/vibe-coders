import { useState, type RefObject } from "react";

import type { LimitKeyDetail, LimitUserDetail } from "@/shared/api/domains/limits-admin";
import { LoadingState } from "@/shared/components/state/PageStates";
import { Badge } from "@/shared/components/ui/Badge";
import { Button } from "@/shared/components/ui/Button";
import { InlineNotice } from "@/shared/components/ui/InlineNotice";
import { KeyValueList } from "@/shared/components/ui/KeyValueList";
import { Sheet } from "@/shared/components/ui/Sheet";
import type { FeatureReadOwner } from "@/shared/hooks/use-feature-read-owner";
import { useDraftGuard } from "@/shared/unsaved/use-draft-guard";
import { formatDateTime, formatKRW, formatNumber } from "@/shared/utils/format";

import { LimitForm } from "./LimitForm";
import { CurrentCell, LimitMeter, RateCell } from "./LimitCells";
import {
  bodyForSections,
  changedSections,
  describeRate,
  draftFromOwn,
  rateSourceLabels,
  validateDraft,
  type LimitDraft,
  type LimitScope,
} from "./limits-model";
import {
  conflictMessage,
  isLimitConflict,
  limitLoosenMessage,
  teamAdminTightenNotice,
  useLimitKeyDetail,
  useLimitUserDetail,
  type LimitWrites,
} from "./use-limits-admin";

interface LimitDetailSheetProps {
  scope: LimitScope;
  id: string;
  owner: FeatureReadOwner;
  writes: LimitWrites;
  returnFocusRef: RefObject<HTMLElement | null>;
  onClose: () => void;
  /** Show the key tab narrowed to this user's keys. */
  onOpenKeys: (userId: string) => void;
  /** Open this user's detail on the user tab. */
  onOpenUser: (userId: string) => void;
}

type Detail = LimitUserDetail | LimitKeyDetail;

interface Baseline {
  revision: string;
  base: LimitDraft;
  draft: LimitDraft;
}

/** One user's or key's limits, with the form that changes them. Mount per target (with a key). */
export function LimitDetailSheet({
  id,
  onClose,
  onOpenKeys,
  onOpenUser,
  owner,
  returnFocusRef,
  scope,
  writes,
}: LimitDetailSheetProps): React.JSX.Element {
  const userDetail = useLimitUserDetail(owner, scope === "user" ? id : "");
  const keyDetail = useLimitKeyDetail(owner, scope === "api_key" ? id : "");
  const query = scope === "user" ? userDetail : keyDetail;
  const detail: Detail | undefined = query.data;

  const [state, setState] = useState<Baseline | null>(null);
  const [conflict, setConflict] = useState(false);
  // A team admin's change the server refused as loosening, with the field it names.
  const [loosen, setLoosen] = useState<string | null>(null);
  const [showErrors, setShowErrors] = useState(false);
  const dirty = state ? changedSections(state.draft, state.base, scope).size > 0 : false;
  // Adopt the server's values when they first arrive, and whenever they change while
  // nothing is being edited. An edit in progress is never overwritten.
  if (detail && (!state || (state.revision !== detail.revision && !dirty))) {
    const base = draftFromOwn(detail.own);
    setState({ revision: detail.revision, base, draft: base });
  }
  const guard = useDraftGuard({ dirty, onDiscard: onClose, keepsDraftOnSamePage: true });
  const canWrite = writes.targetAccess.allowed;
  const errors = state ? validateDraft(state.draft, scope) : {};
  const invalid = Object.keys(errors).length > 0;

  const save = (): void => {
    if (!state || !detail || !canWrite || !dirty) return;
    if (invalid) {
      setShowErrors(true);
      return;
    }
    const body = {
      ...bodyForSections(state.draft, scope, changedSections(state.draft, state.base, scope)),
      revision: state.revision,
    };
    void guard.run(
      () => writes.saveTarget.mutateAsync({ scope, id, body }),
      (error) => {
        setConflict(isLimitConflict(error));
        setLoosen(limitLoosenMessage(error) ?? null);
      },
      (result) => {
        const base = draftFromOwn(result.own);
        setState({ revision: result.revision, base, draft: base });
        setConflict(false);
        setLoosen(null);
        setShowErrors(false);
      },
    );
  };

  const reloadLatest = (): void => {
    void query.refetch().then((result) => {
      if (!result.data) return;
      const base = draftFromOwn(result.data.own);
      setState({ revision: result.data.revision, base, draft: base });
      setConflict(false);
    });
  };

  const title = detail?.label || id;
  const userRow = scope === "user" && detail && "keys" in detail ? (detail as LimitUserDetail) : undefined;
  const keyRow = scope === "api_key" && detail ? (detail as LimitKeyDetail) : undefined;
  const rate = detail?.row.rate_limit;
  // What "기본값 따름" resolves to: the default for a user; the user's override or the default for a key.
  const inherited = {
    rpm: describeRate(rate?.inherited_rpm ?? 0),
    tpm: describeRate(rate?.inherited_tpm ?? 0),
  };

  return (
    <Sheet
      open
      size="wide"
      returnFocusRef={returnFocusRef}
      title={`${scope === "user" ? "사용자" : "API 키"} 한도 · ${title}`}
      description="지출 한도, 속도 제한과 지금의 사용량입니다. 바꾼 값은 저장하는 즉시 적용됩니다."
      onOpenChange={(open) => {
        if (!open) guard.requestClose();
      }}
      footer={
        <>
          <Button onClick={() => guard.requestClose()} disabled={guard.pending}>
            닫기
          </Button>
          <Button
            variant="primary"
            disabled={!canWrite || !dirty || guard.pending || (showErrors && invalid)}
            onClick={save}
          >
            {guard.pending ? "저장 중" : "저장"}
          </Button>
        </>
      }
    >
      {query.isPending ? (
        <LoadingState label="한도를 불러오는 중입니다." />
      ) : query.isError || !detail || !state ? (
        <InlineNotice
          tone="danger"
          actions={
            <Button size="small" onClick={() => void query.refetch()}>
              다시 시도
            </Button>
          }
        >
          한도를 불러오지 못했습니다. 대상이 없거나 볼 수 있는 범위 밖일 수 있습니다.
        </InlineNotice>
      ) : (
        <div className="limits-detail">
          {userRow ? (
            <KeyValueList
              columns={2}
              items={[
                { label: "이메일", value: userRow.row.user.email, mono: true },
                { label: "이름", value: userRow.row.user.name },
                { label: "팀", value: userRow.row.user.team_name || userRow.row.user.team_id || "없음" },
                { label: "역할", value: userRow.row.user.role },
                { label: "이번 달 지출", value: formatKRW(userRow.row.month_spend_krw) },
                {
                  label: "키",
                  value: (
                    <Button
                      size="small"
                      variant="ghost"
                      onClick={() => guard.requestClose(() => onOpenKeys(id))}
                    >
                      키 {formatNumber(userRow.keys.length)}개 한도 보기
                    </Button>
                  ),
                },
              ]}
            />
          ) : null}
          {keyRow ? (
            <KeyValueList
              columns={2}
              items={[
                { label: "키", value: keyRow.row.key.prefix || keyRow.row.key.id, mono: true },
                { label: "상태", value: keyRow.row.key.status },
                {
                  label: "소유자",
                  value: keyRow.row.key.user_id ? (
                    <Button
                      size="small"
                      variant="ghost"
                      onClick={() => guard.requestClose(() => onOpenUser(keyRow.row.key.user_id))}
                    >
                      {keyRow.row.key.user_email || keyRow.row.key.user_id} 한도 보기
                    </Button>
                  ) : (
                    keyRow.row.key.owner || "없음"
                  ),
                },
                { label: "팀", value: keyRow.row.key.team_name || keyRow.row.key.team || "없음" },
                { label: "이번 달 지출", value: formatKRW(keyRow.row.month_spend_krw) },
                {
                  label: "만료",
                  value: keyRow.row.key.expires_at ? formatDateTime(keyRow.row.key.expires_at) : "없음",
                },
                {
                  label: "허용 모델",
                  value: keyRow.row.key.allowed_models.length
                    ? keyRow.row.key.allowed_models.join(", ")
                    : "전체",
                },
                {
                  label: "차단 모델",
                  value: keyRow.row.key.denied_models.length
                    ? keyRow.row.key.denied_models.join(", ")
                    : "없음",
                },
              ]}
            />
          ) : null}

          <section className="limits-detail-section" aria-label="적용 중인 지출 한도">
            <h3>적용 중인 지출 한도</h3>
            {detail.row.quotas.length === 0 ? (
              <p className="limits-muted">적용되는 지출 한도가 없습니다.</p>
            ) : (
              <ul className="limits-quota-list">
                {detail.row.quotas.map((quota) => (
                  <li key={quota.id}>
                    <LimitMeter quota={quota} />
                    <Badge tone={quota.own ? "info" : "muted"}>
                      {quota.own ? "이 대상의 한도" : `상속: ${quota.scope_label || quota.scope}`}
                    </Badge>
                  </li>
                ))}
              </ul>
            )}
          </section>

          {rate ? (
            <section className="limits-detail-section" aria-label="지금의 속도 제한">
              <h3>지금의 속도 제한</h3>
              <div className="limits-detail-rate">
                <RateCell rate={rate} />
                <div>
                  <span className="limits-muted">이 인스턴스의 최근 1분</span>
                  <CurrentCell rate={rate} />
                </div>
                <div>
                  <span className="limits-muted">429 (24시간)</span>
                  <strong>{formatNumber(rate.throttled_24h)}건</strong>
                </div>
              </div>
              <p className="limits-help">
                RPM은 {rateSourceLabels[rate.rpm_source] ?? rate.rpm_source}, TPM은{" "}
                {rateSourceLabels[rate.tpm_source] ?? rate.tpm_source} 설정에서 옵니다. 우선순위는 키 → 사용자
                → 기본값입니다.
              </p>
            </section>
          ) : null}

          {conflict ? (
            <InlineNotice
              tone="warning"
              title="저장하지 못했습니다."
              actions={
                <Button size="small" onClick={reloadLatest}>
                  최신 값 불러오기
                </Button>
              }
            >
              {conflictMessage} 불러오면 지금 입력한 값은 사라집니다.
            </InlineNotice>
          ) : null}
          {loosen ? (
            <InlineNotice tone="danger" title="저장하지 못했습니다.">
              {loosen}
            </InlineNotice>
          ) : null}
          {canWrite ? null : (
            <InlineNotice tone="warning">
              {writes.targetAccess.reason ?? "변경 권한이 없어 읽기만 할 수 있습니다."}
            </InlineNotice>
          )}
          {canWrite && writes.teamAdmin ? (
            <InlineNotice tone="info">
              {teamAdminTightenNotice}. 제한 없음으로 풀거나 값을 올리거나 한도를 없앨 수 없습니다.
            </InlineNotice>
          ) : null}

          <LimitForm
            idPrefix={`limit-${scope}`}
            scope={scope}
            draft={state.draft}
            errors={showErrors ? errors : {}}
            disabled={!canWrite || guard.pending}
            inherited={inherited}
            tightenOnly={writes.teamAdmin}
            onChange={(draft) => {
              setState({ ...state, draft });
              setLoosen(null);
              if (showErrors && Object.keys(validateDraft(draft, scope)).length === 0) setShowErrors(false);
            }}
          />
        </div>
      )}
    </Sheet>
  );
}
