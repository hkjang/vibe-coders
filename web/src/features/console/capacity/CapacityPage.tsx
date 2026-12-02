import { useState } from "react";

import { ConsolePage } from "@/features/console/common/ConsolePage";
import { ConsoleQuery } from "@/features/console/common/ConsoleQuery";
import { ConsoleStat } from "@/features/console/common/ConsoleStat";
import { ConsoleTable, type ConsoleColumn } from "@/features/console/common/ConsoleTable";
import { formatLatency, formatLimit, shortHour } from "@/features/console/common/format";
import { Meter } from "@/features/console/common/Meter";
import { ModelName } from "@/features/console/common/model-columns";
import { TimeBarChart } from "@/features/console/common/TimeBarChart";
import { useConsoleCapacityQuery } from "@/features/console/common/use-console-queries";
import { slotPaint } from "@/features/insights/charts/palette";
import type { ConsoleCapacity, ConsoleCapacityModel } from "@/shared/api/domains/console-usage";
import { Badge, type BadgeProps } from "@/shared/components/ui/Badge";
import { ConsoleEmpty } from "@/features/console/common/ConsoleEmpty";
import { SectionCard } from "@/shared/components/ui/SectionCard";
import { SegmentedControl } from "@/shared/components/ui/SegmentedControl";
import { StatGrid } from "@/shared/components/ui/StatCard";
import { useSearchState } from "@/shared/hooks/use-search-state";
import { useLocaleFormat, useT } from "@/shared/i18n";

import { capacityHours, capacityStatusLabel, parseCapacityHours, type CapacityHours } from "./capacity-model";

export function CapacityPage(): React.JSX.Element {
  const t = useT();
  const [params, update] = useSearchState();
  const hours = parseCapacityHours(params.get("hours"));
  return (
    <ConsolePage
      featureId="my.capacity"
      title={t("용량", "Capacity")}
      description={t(
        "내가 쓴 모델의 응답 시간·처리 속도·상태와 시간대별 최대 사용량입니다.",
        "Latency, throughput and status of the models you used, and your peak load by hour.",
      )}
      actions={
        <SegmentedControl
          label={t("조회 범위", "Window")}
          value={String(hours) as `${CapacityHours}`}
          options={capacityHours.map((value) => ({
            value: String(value) as `${CapacityHours}`,
            label: value === 24 ? t("24시간", "24h") : value === 72 ? t("3일", "3d") : t("7일", "7d"),
            ariaLabel: t(`최근 ${value}시간`, `Last ${value} hours`),
          }))}
          onChange={(next) => update({ hours: next === "24" ? undefined : next })}
        />
      }
    >
      <CapacityContent hours={hours} />
    </ConsolePage>
  );
}

function CapacityContent({ hours }: { hours: CapacityHours }): React.JSX.Element {
  const t = useT();
  const capacity = useConsoleCapacityQuery({ hours });
  return (
    <ConsoleQuery query={capacity} label={t("용량", "capacity")}>
      {(data) => {
        const requests = data.by_hour.reduce((sum, row) => sum + row.requests, 0);
        if (data.models.length === 0 && requests === 0)
          return (
            <ConsoleEmpty
              title={t("이 기간에 사용한 모델이 없습니다", "No model used in this window")}
              description={t(
                "요청을 보내면 그 모델의 응답 시간과 상태가 여기에 나타납니다. 범위를 넓혀 볼 수도 있습니다.",
                "Send a request to see that model's latency and status here, or widen the window.",
              )}
            />
          );
        return (
          <div className="console-stack">
            <Headroom data={data} />
            <ModelsTable rows={data.models} />
            <HourlyChart data={data} />
          </div>
        );
      }}
    </ConsoleQuery>
  );
}

function Headroom({ data }: { data: ConsoleCapacity }) {
  const t = useT();
  const format = useLocaleFormat();
  const peakRpm = Math.max(0, ...data.by_hour.map((row) => row.peak_rpm));
  const peakTpm = Math.max(0, ...data.by_hour.map((row) => row.peak_tpm));
  const requests = data.by_hour.reduce((sum, row) => sum + row.requests, 0);
  return (
    <>
      <StatGrid label={t("기간 요약", "Summary of the window")}>
        <ConsoleStat
          label={t("요청", "Requests")}
          value={format.compact(requests)}
          exact={format.number(requests)}
        />
        <ConsoleStat
          label={t("최대 분당 요청", "Peak requests per minute")}
          value={format.number(peakRpm)}
          hint={t(
            `한도 ${formatLimit(data.limits.rpm, format, t)}`,
            `Limit ${formatLimit(data.limits.rpm, format, t)}`,
          )}
        />
        <ConsoleStat
          label={t("최대 분당 토큰", "Peak tokens per minute")}
          value={format.compact(peakTpm)}
          exact={format.number(peakTpm)}
          hint={t(
            `한도 ${formatLimit(data.limits.tpm, format, t)}`,
            `Limit ${formatLimit(data.limits.tpm, format, t)}`,
          )}
        />
      </StatGrid>
      <SectionCard
        title={t("한도 대비 여유", "Headroom against limits")}
        description={
          data.limits.enabled
            ? t(
                "관측된 최대치가 키 하나의 분당 한도에서 차지하는 비율입니다.",
                "How much of the per-key, per-minute limit your observed peak used.",
              )
            : undefined
        }
      >
        {data.limits.enabled ? (
          <div className="console-meter-grid">
            {data.limits.rpm > 0 ? (
              <Meter
                label={t("분당 요청 (RPM)", "Requests per minute (RPM)")}
                ratio={data.headroom.rpm_ratio ?? peakRpm / data.limits.rpm}
                valueText={`${format.number(peakRpm)} / ${format.number(data.limits.rpm)}`}
                detail={format.percent(data.headroom.rpm_ratio ?? peakRpm / data.limits.rpm, 0)}
              />
            ) : null}
            {data.limits.tpm > 0 ? (
              <Meter
                label={t("분당 토큰 (TPM)", "Tokens per minute (TPM)")}
                ratio={data.headroom.tpm_ratio ?? peakTpm / data.limits.tpm}
                valueText={`${format.number(peakTpm)} / ${format.number(data.limits.tpm)}`}
                detail={format.percent(data.headroom.tpm_ratio ?? peakTpm / data.limits.tpm, 0)}
              />
            ) : null}
          </div>
        ) : (
          <p className="console-note">
            {t(
              "속도 제한이 꺼져 있어 비교할 한도가 없습니다. 관측된 최대치만 표시합니다.",
              "Rate limits are off, so there is no limit to compare with. Only observed peaks are shown.",
            )}
          </p>
        )}
      </SectionCard>
    </>
  );
}

const statusTone: Record<string, BadgeProps["tone"]> = {
  healthy: "success",
  degraded: "warning",
  down: "danger",
};

function ModelsTable({ rows }: { rows: readonly ConsoleCapacityModel[] }) {
  const t = useT();
  const format = useLocaleFormat();
  const columns: ConsoleColumn<ConsoleCapacityModel>[] = [
    {
      id: "model",
      header: t("모델", "Model"),
      rowHeader: true,
      sortValue: (row) => row.model,
      cell: (row) => <ModelName model={row.model} provider={row.provider} />,
    },
    {
      id: "status",
      header: t("상태", "Status"),
      sortValue: (row) => row.status,
      cell: (row) => (
        <Badge tone={statusTone[row.status] ?? "muted"}>{capacityStatusLabel(row.status, t)}</Badge>
      ),
    },
    {
      id: "requests",
      header: t("요청", "Requests"),
      numeric: true,
      sortValue: (row) => row.requests,
      cell: (row) => format.number(row.requests),
    },
    {
      id: "error_rate",
      header: t("오류율", "Error rate"),
      numeric: true,
      sortValue: (row) => row.error_rate,
      cell: (row) => format.percent(row.error_rate),
    },
    {
      id: "p50",
      header: t("P50 응답", "P50 latency"),
      numeric: true,
      sortValue: (row) => row.p50_latency_ms,
      cell: (row) => formatLatency(row.p50_latency_ms),
    },
    {
      id: "p95",
      header: t("P95 응답", "P95 latency"),
      numeric: true,
      sortValue: (row) => row.p95_latency_ms,
      cell: (row) => formatLatency(row.p95_latency_ms),
    },
    {
      id: "first_chunk",
      header: t("첫 토큰 (P50)", "First token (P50)"),
      numeric: true,
      sortValue: (row) => row.p50_first_chunk_ms,
      cell: (row) => formatLatency(row.p50_first_chunk_ms),
    },
    {
      id: "throughput",
      header: t("초당 출력 토큰", "Output tokens / sec"),
      numeric: true,
      sortValue: (row) => row.output_tokens_per_sec ?? -1,
      cell: (row) => format.number(row.output_tokens_per_sec, 1),
    },
  ];
  return (
    <SectionCard
      title={t("모델별 성능", "Performance by model")}
      description={t(
        "내 요청으로 측정한 값입니다. 상태는 공급자 상태 점검 결과입니다.",
        "Measured from your own requests. Status comes from the provider health check.",
      )}
    >
      <ConsoleTable
        caption={t("모델별 성능", "Performance by model")}
        columns={columns}
        rows={rows}
        rowKey={(row) => row.model}
        initialSort={{ id: "requests", direction: "desc" }}
        empty={t("이 기간에 사용한 모델이 없습니다.", "No model used in this window.")}
      />
    </SectionCard>
  );
}

type HourMetric = "requests" | "peak_rpm" | "peak_tpm";

function HourlyChart({ data }: { data: ConsoleCapacity }) {
  const t = useT();
  const format = useLocaleFormat();
  const [metric, setMetric] = useState<HourMetric>("requests");
  const labels: Record<HourMetric, string> = {
    requests: t("시간대별 요청", "Requests per hour"),
    peak_rpm: t("시간대별 최대 분당 요청", "Peak requests per minute, by hour"),
    peak_tpm: t("시간대별 최대 분당 토큰", "Peak tokens per minute, by hour"),
  };
  const limit = metric === "peak_rpm" ? data.limits.rpm : metric === "peak_tpm" ? data.limits.tpm : 0;
  return (
    <SectionCard
      title={labels[metric]}
      actions={
        <SegmentedControl
          label={t("그래프 지표", "Chart metric")}
          value={metric}
          onChange={setMetric}
          options={[
            { value: "requests", label: t("요청", "Requests") },
            { value: "peak_rpm", label: t("최대 RPM", "Peak RPM") },
            { value: "peak_tpm", label: t("최대 TPM", "Peak TPM") },
          ]}
        />
      }
    >
      <TimeBarChart
        caption={labels[metric]}
        buckets={data.by_hour.map((row) => row.hour)}
        series={[
          {
            id: metric,
            label: labels[metric],
            values: data.by_hour.map((row) => row[metric]),
            paint: slotPaint(metric === "requests" ? 1 : metric === "peak_rpm" ? 3 : 7),
          },
        ]}
        format={(value) => format.number(value)}
        formatAxis={(value) => format.compact(value)}
        bucketLabel={(hour) => shortHour(hour, t)}
        reference={
          data.limits.enabled && limit > 0
            ? { value: limit, label: t(`한도 ${format.number(limit)}`, `Limit ${format.number(limit)}`) }
            : undefined
        }
      />
    </SectionCard>
  );
}
