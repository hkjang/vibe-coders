import { useState } from "react";

import { ConsolePage } from "@/features/console/common/ConsolePage";
import { ConsoleQuery } from "@/features/console/common/ConsoleQuery";
import { ConsoleStat } from "@/features/console/common/ConsoleStat";
import { ConsoleTable, type ConsoleColumn } from "@/features/console/common/ConsoleTable";
import { ConsoleFilterBar } from "@/features/console/common/ConsoleFilterBar";
import { useConsoleFilters } from "@/features/console/common/filters";
import { changeHint, formatLatency, shortDay } from "@/features/console/common/format";
import { KeyName, ModelName } from "@/features/console/common/model-columns";
import { NoKeysNotice, NoUsage } from "@/features/console/common/usage-empty";
import { TimeBarChart } from "@/features/console/common/TimeBarChart";
import { useConsoleUsageQuery } from "@/features/console/common/use-console-queries";
import { modelDaySeries, otherModelId, uncachedInput } from "@/features/console/common/usage-series";
import { slotPaint } from "@/features/insights/charts/palette";
import type { ConsoleUsage, ConsoleUsageKey, ConsoleUsageModel } from "@/shared/api/domains/console-usage";
import { SectionCard } from "@/shared/components/ui/SectionCard";
import { SegmentedControl } from "@/shared/components/ui/SegmentedControl";
import { StatGrid } from "@/shared/components/ui/StatCard";
import { useLocaleFormat, useT } from "@/shared/i18n";

export function UsagePage(): React.JSX.Element {
  const t = useT();
  return (
    <ConsolePage
      featureId="my.usage"
      title={t("사용량", "Usage")}
      description={t(
        "내 키로 보낸 요청과 토큰을 일별·모델별·키별로 봅니다.",
        "Requests and tokens sent with your keys, by day, model and key.",
      )}
    >
      <UsageContent />
    </ConsolePage>
  );
}

function UsageContent(): React.JSX.Element {
  const t = useT();
  const filters = useConsoleFilters();
  const usage = useConsoleUsageQuery({ days: filters.days, model: filters.model, key_id: filters.key });
  return (
    <>
      <ConsoleFilterBar filters={filters} />
      <ConsoleQuery query={usage} label={t("사용량", "usage")}>
        {(data) => (
          <div className="console-stack">
            {!data.has_keys ? <NoKeysNotice /> : null}
            <UsageStats data={data} />
            {data.totals.requests === 0 ? (
              <NoUsage filtered={Boolean(filters.model || filters.key)} />
            ) : (
              <>
                <DailyChart data={data} />
                <ModelDayChart data={data} />
                <ByModel rows={data.by_model} />
                <ByKey rows={data.by_key} />
              </>
            )}
          </div>
        )}
      </ConsoleQuery>
    </>
  );
}

function UsageStats({ data }: { data: ConsoleUsage }) {
  const t = useT();
  const format = useLocaleFormat();
  const { totals, previous } = data;
  const stat = (label: string, current: number, before: number) => (
    <ConsoleStat
      label={label}
      value={format.compact(current)}
      exact={format.number(current)}
      hint={changeHint(current, before, t)}
    />
  );
  return (
    <StatGrid label={t("기간 합계", "Totals for the period")}>
      {stat(t("요청", "Requests"), totals.requests, previous.requests)}
      {stat(t("입력 토큰", "Input tokens"), totals.input_tokens, previous.input_tokens)}
      {stat(t("출력 토큰", "Output tokens"), totals.output_tokens, previous.output_tokens)}
      {stat(t("캐시된 토큰", "Cached tokens"), totals.cached_tokens, previous.cached_tokens)}
      <ConsoleStat
        label={t("오류", "Errors")}
        value={format.number(totals.errors)}
        tone={totals.errors > 0 ? "warning" : "default"}
        hint={
          totals.requests > 0
            ? t(
                `오류율 ${format.percent(totals.errors / totals.requests)}`,
                `${format.percent(totals.errors / totals.requests)} of requests`,
              )
            : undefined
        }
      />
      <ConsoleStat
        label={t("평균 응답 시간", "Average latency")}
        value={formatLatency(totals.avg_latency_ms)}
        hint={
          previous.avg_latency_ms > 0
            ? t(
                `이전 기간 ${formatLatency(previous.avg_latency_ms)}`,
                `${formatLatency(previous.avg_latency_ms)} in the previous period`,
              )
            : undefined
        }
      />
    </StatGrid>
  );
}

type DailyMetric = "tokens" | "requests";

function DailyChart({ data }: { data: ConsoleUsage }) {
  const t = useT();
  const format = useLocaleFormat();
  const [metric, setMetric] = useState<DailyMetric>("tokens");
  const buckets = data.by_day.map((row) => row.day);
  const series =
    metric === "tokens"
      ? [
          {
            id: "input",
            label: t("입력 (캐시 제외)", "Input (uncached)"),
            values: data.by_day.map(uncachedInput),
            paint: slotPaint(1),
          },
          {
            id: "cached",
            label: t("캐시된 입력", "Cached input"),
            values: data.by_day.map((row) => Math.min(row.cached_tokens, row.input_tokens)),
            paint: slotPaint(3),
          },
          {
            id: "output",
            label: t("출력", "Output"),
            values: data.by_day.map((row) => row.output_tokens),
            paint: slotPaint(2),
          },
        ]
      : [
          {
            id: "requests",
            label: t("요청", "Requests"),
            values: data.by_day.map((row) => row.requests),
            paint: slotPaint(1),
          },
        ];
  return (
    <SectionCard
      title={metric === "tokens" ? t("일별 토큰", "Tokens per day") : t("일별 요청", "Requests per day")}
      description={t(
        `${format.date(data.period.from)} – ${format.date(data.period.to)} · 날짜 기준 ${data.period.timezone}`,
        `${format.date(data.period.from)} – ${format.date(data.period.to)} · days in ${data.period.timezone}`,
      )}
      actions={
        <SegmentedControl
          label={t("그래프 지표", "Chart metric")}
          value={metric}
          onChange={setMetric}
          options={[
            { value: "tokens", label: t("토큰", "Tokens") },
            { value: "requests", label: t("요청", "Requests") },
          ]}
        />
      }
    >
      <TimeBarChart
        caption={metric === "tokens" ? t("일별 토큰", "Tokens per day") : t("일별 요청", "Requests per day")}
        buckets={buckets}
        series={series}
        format={(value) => format.number(value)}
        formatAxis={(value) => format.compact(value)}
        bucketLabel={(day) => shortDay(day)}
      />
    </SectionCard>
  );
}

function ModelDayChart({ data }: { data: ConsoleUsage }) {
  const t = useT();
  const format = useLocaleFormat();
  const { buckets, series } = modelDaySeries(data, "total_tokens");
  if (series.length === 0) return null;
  return (
    <SectionCard
      title={t("모델별 일별 토큰", "Tokens per day by model")}
      description={t(
        "비용이 큰 모델 8개와 나머지를 묶은 '기타'입니다.",
        "The eight most expensive models, with the rest summed as “Other”.",
      )}
    >
      <TimeBarChart
        caption={t("모델별 일별 토큰", "Tokens per day by model")}
        buckets={buckets}
        series={series.map((item) => ({
          ...item,
          label: item.model === otherModelId ? t("기타", "Other") : item.model,
        }))}
        format={(value) => format.number(value)}
        formatAxis={(value) => format.compact(value)}
        bucketLabel={(day) => shortDay(day)}
      />
    </SectionCard>
  );
}

function ByModel({ rows }: { rows: readonly ConsoleUsageModel[] }) {
  const t = useT();
  const format = useLocaleFormat();
  const columns: ConsoleColumn<ConsoleUsageModel>[] = [
    {
      id: "model",
      header: t("모델", "Model"),
      rowHeader: true,
      sortValue: (row) => row.model,
      cell: (row) => <ModelName model={row.model} provider={row.provider} />,
    },
    {
      id: "requests",
      header: t("요청", "Requests"),
      numeric: true,
      sortValue: (row) => row.requests,
      cell: (row) => format.number(row.requests),
    },
    {
      id: "input",
      header: t("입력", "Input"),
      numeric: true,
      sortValue: (row) => row.input_tokens,
      cell: (row) => format.number(row.input_tokens),
    },
    {
      id: "output",
      header: t("출력", "Output"),
      numeric: true,
      sortValue: (row) => row.output_tokens,
      cell: (row) => format.number(row.output_tokens),
    },
    {
      id: "cached",
      header: t("캐시", "Cached"),
      numeric: true,
      sortValue: (row) => row.cached_tokens,
      cell: (row) => format.number(row.cached_tokens),
    },
    {
      id: "errors",
      header: t("오류", "Errors"),
      numeric: true,
      sortValue: (row) => row.errors,
      cell: (row) => format.number(row.errors),
    },
    {
      id: "latency",
      header: t("평균 응답", "Avg latency"),
      numeric: true,
      sortValue: (row) => row.avg_latency_ms,
      cell: (row) => formatLatency(row.avg_latency_ms),
    },
  ];
  return (
    <SectionCard title={t("모델별", "By model")}>
      <ConsoleTable
        caption={t("모델별 사용량", "Usage by model")}
        columns={columns}
        rows={rows}
        rowKey={(row) => row.model}
        initialSort={{ id: "requests", direction: "desc" }}
        empty={t("이 조건에 해당하는 모델이 없습니다.", "No model matches these filters.")}
      />
    </SectionCard>
  );
}

function ByKey({ rows }: { rows: readonly ConsoleUsageKey[] }) {
  const t = useT();
  const format = useLocaleFormat();
  const columns: ConsoleColumn<ConsoleUsageKey>[] = [
    {
      id: "key",
      header: t("API 키", "API key"),
      rowHeader: true,
      sortValue: (row) => row.name,
      cell: (row) => <KeyName name={row.name} prefix={row.prefix} />,
    },
    {
      id: "requests",
      header: t("요청", "Requests"),
      numeric: true,
      sortValue: (row) => row.requests,
      cell: (row) => format.number(row.requests),
    },
    {
      id: "tokens",
      header: t("총 토큰", "Total tokens"),
      numeric: true,
      sortValue: (row) => row.total_tokens,
      cell: (row) => format.number(row.total_tokens),
    },
    {
      id: "last_used",
      header: t("마지막 사용", "Last used"),
      sortValue: (row) => row.last_used_at,
      cell: (row) => <span className="console-nowrap">{format.dateTime(row.last_used_at)}</span>,
    },
  ];
  return (
    <SectionCard title={t("키별", "By key")}>
      <ConsoleTable
        caption={t("키별 사용량", "Usage by key")}
        columns={columns}
        rows={rows}
        rowKey={(row) => row.key_id}
        initialSort={{ id: "requests", direction: "desc" }}
        empty={t("이 조건에 해당하는 키가 없습니다.", "No key matches these filters.")}
      />
    </SectionCard>
  );
}
