import { Pause, Play, RefreshCw } from "lucide-react";
import { useRef, useState } from "react";

import { QueryNotice } from "@/features/access/access-ui";
import {
  liveSorts,
  liveWindows,
  type LiveGroup,
  type LiveKey,
  type LiveSort,
  type LiveWindow,
} from "@/shared/api/domains/limits-admin";
import { EmptyState } from "@/shared/components/ui/EmptyState";
import { LoadingState } from "@/shared/components/state/PageStates";
import { Badge } from "@/shared/components/ui/Badge";
import { Button } from "@/shared/components/ui/Button";
import { ConfirmDialog } from "@/shared/components/ui/ConfirmDialog";
import { InlineNotice } from "@/shared/components/ui/InlineNotice";
import { Select } from "@/shared/components/ui/Select";
import { StatCard, StatGrid } from "@/shared/components/ui/StatCard";
import { Toolbar } from "@/shared/components/ui/Toolbar";
import type { FeatureReadOwner } from "@/shared/hooks/use-feature-read-owner";
import { formatDateTime, formatNumber, formatPercent } from "@/shared/utils/format";

import { liveRefreshMs, useLimitLive, type LimitWrites } from "./use-limits-admin";

const windowLabels: Readonly<Record<LiveWindow, string>> = {
  60: "최근 1분",
  300: "최근 5분",
  900: "최근 15분",
  3600: "최근 1시간",
};

const sortLabels: Readonly<Record<LiveSort, string>> = {
  tokens: "토큰 많은 순",
  requests: "요청 많은 순",
  throttled: "429 많은 순",
  errors: "오류 많은 순",
};

const livePageSize = 50;

interface LimitLiveTabProps {
  owner: FeatureReadOwner;
  writes: LimitWrites;
}

interface PendingStatus {
  key: LiveKey;
  group: LiveGroup;
  status: "active" | "disabled";
}

/**
 * Who is using the gateway right now: requests and tokens per minute by user, with each
 * user's keys and a way to suspend one at once (docs/ADMIN_GUIDE.md "실시간 사용량").
 */
export function LimitLiveTab({ owner, writes }: LimitLiveTabProps): React.JSX.Element {
  const [windowSeconds, setWindowSeconds] = useState<LiveWindow>(60);
  const [sort, setSort] = useState<LiveSort>("tokens");
  const [live, setLive] = useState(true);
  const [pending, setPending] = useState<PendingStatus | undefined>();
  const triggerRef = useRef<HTMLButtonElement | null>(null);
  const query = { window: windowSeconds, sort, limit: livePageSize };
  const usage = useLimitLive(owner, query, true, live && pending === undefined);
  const data = usage.data;
  const canWrite = writes.targetAccess.allowed;

  return (
    <div className="access-stack limits-live">
      <Toolbar label="실시간 사용량 보기 설정">
        <label className="limits-filter">
          <span>기간</span>
          <Select
            value={String(windowSeconds)}
            onChange={(event) => setWindowSeconds(Number(event.target.value) as LiveWindow)}
          >
            {liveWindows.map((value) => (
              <option key={value} value={value}>
                {windowLabels[value]}
              </option>
            ))}
          </Select>
        </label>
        <label className="limits-filter">
          <span>정렬</span>
          <Select value={sort} onChange={(event) => setSort(event.target.value as LiveSort)}>
            {liveSorts.map((value) => (
              <option key={value} value={value}>
                {sortLabels[value]}
              </option>
            ))}
          </Select>
        </label>
        <Button aria-pressed={!live} onClick={() => setLive((value) => !value)}>
          {live ? <Pause aria-hidden="true" /> : <Play aria-hidden="true" />}
          {live ? "자동 갱신 멈춤" : "자동 갱신 다시 시작"}
        </Button>
        <Button onClick={() => void usage.refetch()} disabled={usage.isFetching}>
          <RefreshCw aria-hidden="true" /> 지금 갱신
        </Button>
      </Toolbar>
      <p className="limits-muted" aria-live="polite">
        {live ? `${String(liveRefreshMs / 1000)}초마다 자동으로 갱신합니다.` : "자동 갱신을 멈췄습니다."}
        {data?.latest_at ? ` 최신 집계 ${formatDateTime(data.latest_at).slice(11, 19)}` : ""}
        {data && data.instances > 1 ? ` · 게이트웨이 ${formatNumber(data.instances)}대 합산` : ""}
        {" · 10초 단위로 모아 끝난 요청만 셉니다."}
      </p>

      {data && !data.collector.enabled ? (
        <InlineNotice tone="warning">
          이 게이트웨이에서 실시간 사용량 수집이 꺼져 있습니다(LIVE_USAGE_ENABLED). 다른 게이트웨이가 모은
          값만 보입니다.
        </InlineNotice>
      ) : null}
      {data &&
      data.collector.dropped_events + data.collector.dropped_rows + data.collector.failed_rows > 0 ? (
        <InlineNotice tone="warning">
          이 게이트웨이가 일부 사용량을 집계하지 못했습니다(대기열 초과{" "}
          {formatNumber(data.collector.dropped_events + data.collector.dropped_rows)}건, 저장 실패{" "}
          {formatNumber(data.collector.failed_rows)}건). 요청 처리에는 영향이 없으며, 정확한 사용량은 요청
          로그와 한도 집계로 확인하세요.
        </InlineNotice>
      ) : null}

      {usage.isError ? (
        <QueryNotice
          error={usage.error}
          hasData={Boolean(data)}
          label="실시간 사용량"
          onRetry={() => void usage.refetch()}
        />
      ) : null}

      {data ? (
        <StatGrid label="전체 실시간 사용량">
          <StatCard label="분당 요청 (RPM)" value={formatNumber(data.totals.rpm, 1)} />
          <StatCard label="분당 토큰 (TPM)" value={formatNumber(Math.round(data.totals.tpm))} />
          <StatCard label="사용 중인 사용자" value={formatNumber(data.totals.active_groups)} />
          <StatCard label="사용 중인 키" value={formatNumber(data.totals.active_keys)} />
          <StatCard
            label="429 · 오류"
            tone={data.totals.throttled + data.totals.errors > 0 ? "warning" : "default"}
            value={`${formatNumber(data.totals.throttled)} · ${formatNumber(data.totals.errors)}`}
          />
        </StatGrid>
      ) : null}

      {usage.isPending ? (
        <LoadingState label="실시간 사용량을 불러오는 중입니다." />
      ) : data && data.groups.length === 0 ? (
        <EmptyState
          title={`${windowLabels[windowSeconds]} 동안 끝난 요청이 없습니다.`}
          description="요청이 끝나면 10초 안에 이곳에 나타납니다."
        />
      ) : data ? (
        <div className="data-table-shell">
          <div className="data-table-scroll">
            <table className="data-table limits-table limits-live-table" aria-label="실시간 사용량 순위">
              <thead>
                <tr>
                  <th scope="col">순위</th>
                  <th scope="col">사용자</th>
                  <th scope="col">RPM</th>
                  <th scope="col">TPM</th>
                  <th scope="col">토큰 비중</th>
                  <th scope="col">429 · 오류</th>
                  <th scope="col">키</th>
                </tr>
              </thead>
              <tbody>
                {data.groups.map((group, index) => (
                  <tr key={group.id}>
                    <td className="limits-live-rank">{index + 1}</td>
                    <td>
                      <div className="limits-who">
                        <strong>{group.label || groupFallback(group)}</strong>
                        <span className="limits-muted">{group.team || "팀 없음"}</span>
                      </div>
                    </td>
                    <td>
                      <RateFigure value={group.rpm} limit={group.limit_user_rpm} label="사용자 RPM 상한" />
                    </td>
                    <td>
                      <RateFigure value={group.tpm} limit={group.limit_user_tpm} label="사용자 TPM 상한" />
                    </td>
                    <td>{formatPercent(group.token_share, 1)}</td>
                    <td>
                      {formatNumber(group.throttled)} · {formatNumber(group.errors)}
                    </td>
                    <td>
                      <ul
                        className="limits-live-keys"
                        aria-label={`${group.label || groupFallback(group)}의 키`}
                      >
                        {group.keys.map((key) => (
                          <li key={key.id}>
                            <div className="limits-live-key-head">
                              <span className="limits-live-key-name">{key.name || key.id}</span>
                              <KeyStatus status={key.status} registered={key.registered} />
                            </div>
                            <span className="limits-muted">
                              RPM {formatNumber(key.rpm, 1)}
                              {key.limit_rpm > 0 ? ` / ${formatNumber(key.limit_rpm)}` : ""} · TPM{" "}
                              {formatNumber(Math.round(key.tpm))}
                              {key.limit_tpm > 0 ? ` / ${formatNumber(key.limit_tpm)}` : ""}
                            </span>
                            {key.registered && key.revision ? (
                              <Button
                                size="small"
                                variant={key.status === "disabled" ? "secondary" : "danger"}
                                disabled={!canWrite}
                                title={writes.targetAccess.reason}
                                aria-label={`${key.name || key.id} ${key.status === "disabled" ? "다시 사용" : "일시정지"}`}
                                onClick={(event) => {
                                  triggerRef.current = event.currentTarget;
                                  setPending({
                                    key,
                                    group,
                                    status: key.status === "disabled" ? "active" : "disabled",
                                  });
                                }}
                              >
                                {key.status === "disabled" ? (
                                  <>
                                    <Play aria-hidden="true" /> 다시 사용
                                  </>
                                ) : (
                                  <>
                                    <Pause aria-hidden="true" /> 일시정지
                                  </>
                                )}
                              </Button>
                            ) : null}
                          </li>
                        ))}
                      </ul>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </div>
      ) : null}

      <ConfirmDialog
        open={pending !== undefined}
        onOpenChange={(open) => {
          if (!open) setPending(undefined);
        }}
        returnFocusRef={triggerRef}
        tone={pending?.status === "disabled" ? "danger" : "primary"}
        title={pending?.status === "active" ? "키 다시 사용" : "키 일시정지"}
        description={
          pending
            ? pending.status === "disabled"
              ? `${pending.key.name || pending.key.id} 키를 바로 막습니다. 이 키로 오는 다음 요청부터 거절되고, 같은 사용자의 다른 키는 그대로 동작합니다. 언제든 다시 사용하게 할 수 있습니다.`
              : `${pending.key.name || pending.key.id} 키로 다시 요청할 수 있게 합니다.`
            : ""
        }
        confirmLabel={pending?.status === "active" ? "다시 사용" : "일시정지"}
        confirmDisabled={!canWrite}
        requireReason
        onConfirm={async (reason) => {
          if (!pending) return;
          await writes.setKeyStatus.mutateAsync({
            id: pending.key.id,
            status: pending.status,
            reason,
            revision: pending.key.revision,
          });
        }}
      />
    </div>
  );
}

function groupFallback(group: LiveGroup): string {
  return group.user_id ? group.user_id : group.id.replace(/^key:/u, "");
}

/** A per-minute figure and, when there is one, the limit it runs against. */
function RateFigure({ value, limit, label }: { value: number; limit: number; label: string }) {
  const shown = value >= 100 ? formatNumber(Math.round(value)) : formatNumber(value, 1);
  if (limit <= 0) return <strong>{shown}</strong>;
  const ratio = value / limit;
  const percent = Math.min(100, Math.round(ratio * 100));
  return (
    <div className="limits-meter" data-tone={ratio >= 1 ? "danger" : ratio >= 0.8 ? "warning" : "default"}>
      <strong>{shown}</strong>
      <div
        className="limits-meter-track"
        role="meter"
        aria-label={label}
        aria-valuemin={0}
        aria-valuemax={100}
        aria-valuenow={percent}
        aria-valuetext={`${shown} / ${formatNumber(limit)}`}
      >
        <span className="limits-meter-fill" style={{ width: `${String(percent)}%` }} />
      </div>
      <span className="limits-muted">상한 {formatNumber(limit)}</span>
    </div>
  );
}

function KeyStatus({ status, registered }: { status: string; registered: boolean }) {
  if (!registered) return <Badge tone="muted">관리 키 아님</Badge>;
  if (status === "disabled") return <Badge tone="danger">일시정지됨</Badge>;
  if (status === "active") return <Badge tone="success">사용 중</Badge>;
  return <Badge tone="muted">{status || "알 수 없음"}</Badge>;
}
