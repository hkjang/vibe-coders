import type { LimitQuota, LimitRate } from "@/shared/api/domains/limits-admin";
import { Badge } from "@/shared/components/ui/Badge";
import { formatDateTime, formatKRW, formatNumber, formatPercent } from "@/shared/utils/format";

import {
  describeRate,
  meterTone,
  periodLabels,
  primaryQuota,
  quotaUsageText,
  rateSourceLabels,
  scopeLabels,
} from "./limits-model";

/** A used/limit bar; the numbers are always written out next to it. */
export function LimitMeter({ quota }: { quota: LimitQuota }): React.JSX.Element {
  const ratio = Number.isFinite(quota.ratio) ? Math.max(0, quota.ratio) : 0;
  const percent = Math.min(100, Math.round(ratio * 100));
  const label = `${scopeLabels[quota.scope] ?? quota.scope} ${periodLabels[quota.period] ?? quota.period} 한도`;
  const text = quotaUsageText(quota);
  return (
    <div className="limits-meter" data-tone={meterTone(ratio)}>
      <div className="limits-meter-head">
        <span>{label}</span>
        <strong>{formatPercent(ratio, 0)}</strong>
      </div>
      <div
        className="limits-meter-track"
        role="meter"
        aria-label={label}
        aria-valuemin={0}
        aria-valuemax={100}
        aria-valuenow={percent}
        aria-valuetext={`${text} (${formatPercent(ratio, 0)})`}
      >
        <span className="limits-meter-fill" style={{ width: `${String(percent)}%` }} />
      </div>
      <span className="limits-meter-text">
        {text} · {formatDateTime(quota.resets_at).slice(5, 16)} 초기화
      </span>
    </div>
  );
}

/** The spend column: the quota closest to its limit, or the month's spend when none applies. */
export function SpendCell({ quotas, monthSpend }: { quotas: readonly LimitQuota[]; monthSpend: number }) {
  const quota = primaryQuota(quotas);
  return (
    <div className="limits-spend">
      {quota ? <LimitMeter quota={quota} /> : <span className="limits-muted">한도 없음</span>}
      <span className="limits-muted">
        이번 달 {formatKRW(monthSpend)}
        {quotas.length > 1 ? ` · 한도 ${String(quotas.length)}개` : ""}
      </span>
    </div>
  );
}

export function SourceBadge({ source }: { source: string }): React.JSX.Element {
  const tone = source === "api_key" ? "info" : source === "user" ? "warning" : "muted";
  return <Badge tone={tone}>{rateSourceLabels[source] ?? source}</Badge>;
}

/** The rate column: the effective per-key limit, where it comes from and, in a list, the current rate. */
export function RateCell({
  rate,
  showCurrent = false,
}: {
  rate: LimitRate;
  showCurrent?: boolean;
}): React.JSX.Element {
  const sameSource = rate.rpm_source === rate.tpm_source;
  return (
    <div className="limits-rate">
      <span>
        RPM {describeRate(rate.rpm)} {sameSource ? null : <SourceBadge source={rate.rpm_source} />}
      </span>
      <span>
        TPM {describeRate(rate.tpm)} {sameSource ? null : <SourceBadge source={rate.tpm_source} />}
      </span>
      {sameSource ? <SourceBadge source={rate.rpm_source} /> : null}
      {rate.user_rpm > 0 || rate.user_tpm > 0 ? (
        <span className="limits-muted">
          사용자 합계 상한 {rate.user_rpm > 0 ? `RPM ${formatNumber(rate.user_rpm)}` : ""}
          {rate.user_rpm > 0 && rate.user_tpm > 0 ? " · " : ""}
          {rate.user_tpm > 0 ? `TPM ${formatNumber(rate.user_tpm)}` : ""}
        </span>
      ) : null}
      {showCurrent ? (
        <span className="limits-muted">
          지금 {formatNumber(rate.current_rpm)} 요청 · {formatNumber(rate.current_tpm)} 토큰
        </span>
      ) : null}
    </div>
  );
}

export function CurrentCell({ rate }: { rate: LimitRate }): React.JSX.Element {
  return (
    <span className="limits-current">
      {formatNumber(rate.current_rpm)} 요청
      <br />
      {formatNumber(rate.current_tpm)} 토큰
    </span>
  );
}

export function ThrottledCell({ count }: { count: number }): React.JSX.Element {
  return count > 0 ? (
    <Badge tone="danger">{formatNumber(count)}건</Badge>
  ) : (
    <span className="limits-muted">0</span>
  );
}
