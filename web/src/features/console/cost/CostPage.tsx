import { ConsolePage } from "@/features/console/common/ConsolePage";
import { ConsoleQuery } from "@/features/console/common/ConsoleQuery";
import { ConsoleStat } from "@/features/console/common/ConsoleStat";
import { ConsoleTable, type ConsoleColumn } from "@/features/console/common/ConsoleTable";
import { ConsoleFilterBar } from "@/features/console/common/ConsoleFilterBar";
import { useConsoleFilters } from "@/features/console/common/filters";
import { changeHint, shareOf, shortDay } from "@/features/console/common/format";
import { KeyName, ModelName, UnitPrice } from "@/features/console/common/model-columns";
import { TimeBarChart } from "@/features/console/common/TimeBarChart";
import { NoKeysNotice, NoUsage } from "@/features/console/common/usage-empty";
import { useConsoleUsageQuery } from "@/features/console/common/use-console-queries";
import { RankedBars } from "@/features/insights/charts/RankedBars";
import { slotPaint } from "@/features/insights/charts/palette";
import type { ConsoleUsage, ConsoleUsageKey, ConsoleUsageModel } from "@/shared/api/domains/console-usage";
import { InlineNotice } from "@/shared/components/ui/InlineNotice";
import { SectionCard } from "@/shared/components/ui/SectionCard";
import { StatGrid } from "@/shared/components/ui/StatCard";
import { useLocaleFormat, useT } from "@/shared/i18n";

export function CostPage(): React.JSX.Element {
  const t = useT();
  return (
    <ConsolePage
      featureId="my.cost"
      title={t("비용", "Cost")}
      description={t(
        "내 키로 쓴 비용을 일별·모델별·키별로 봅니다. 금액은 원(KRW)입니다.",
        "What your keys spent, by day, model and key. Amounts are in KRW.",
      )}
    >
      <CostContent />
    </ConsolePage>
  );
}

function CostContent(): React.JSX.Element {
  const t = useT();
  const filters = useConsoleFilters();
  const usage = useConsoleUsageQuery({ days: filters.days, model: filters.model, key_id: filters.key });
  return (
    <>
      <ConsoleFilterBar filters={filters} />
      <ConsoleQuery query={usage} label={t("비용", "cost")}>
        {(data) => {
          const unpriced = data.by_model.filter((row) => row.price === null);
          return (
            <div className="console-stack">
              {!data.has_keys ? <NoKeysNotice /> : null}
              <CostStats data={data} days={filters.days} />
              {unpriced.length > 0 ? (
                <InlineNotice
                  tone="warning"
                  title={t(
                    `단가가 등록되지 않은 모델 ${unpriced.length}개`,
                    `${unpriced.length} model(s) without a registered price`,
                  )}
                >
                  {t(
                    `${unpriced.map((row) => row.model).join(", ")} — 이 모델의 비용은 0으로 집계될 수 있어 실제 비용이 합계보다 클 수 있습니다.`,
                    `${unpriced.map((row) => row.model).join(", ")} — their cost may be counted as 0, so the real cost can be higher than the total.`,
                  )}
                </InlineNotice>
              ) : null}
              {data.totals.requests === 0 ? (
                <NoUsage filtered={Boolean(filters.model || filters.key)} />
              ) : (
                <>
                  <DailyCost data={data} />
                  <CostByModel data={data} />
                  <CostByKey rows={data.by_key} total={data.totals.cost_krw} />
                </>
              )}
            </div>
          );
        }}
      </ConsoleQuery>
    </>
  );
}

function CostStats({ data, days }: { data: ConsoleUsage; days: number }) {
  const t = useT();
  const format = useLocaleFormat();
  const { totals, previous } = data;
  const span = data.period.days > 0 ? data.period.days : days;
  return (
    <StatGrid label={t("비용 요약", "Cost summary")}>
      <ConsoleStat
        label={t("총 비용", "Total cost")}
        value={format.krw(totals.cost_krw)}
        hint={changeHint(totals.cost_krw, previous.cost_krw, t)}
      />
      <ConsoleStat
        label={t("이전 기간", "Previous period")}
        value={format.krw(previous.cost_krw)}
        hint={
          data.period.prev_from
            ? `${format.date(data.period.prev_from)} – ${format.date(data.period.prev_to)}`
            : undefined
        }
      />
      <ConsoleStat
        label={t("일 평균", "Daily average")}
        value={format.krw(totals.cost_krw / span)}
        hint={t(`${span}일 기준`, `over ${span} days`)}
      />
      <ConsoleStat
        label={t("요청당 평균", "Average per request")}
        value={totals.requests > 0 ? format.krw(totals.cost_krw / totals.requests) : "—"}
        hint={t(`요청 ${format.number(totals.requests)}건`, `${format.number(totals.requests)} requests`)}
      />
    </StatGrid>
  );
}

function DailyCost({ data }: { data: ConsoleUsage }) {
  const t = useT();
  const format = useLocaleFormat();
  return (
    <SectionCard
      title={t("일별 비용", "Cost per day")}
      description={t(
        `${format.date(data.period.from)} – ${format.date(data.period.to)} · 날짜 기준 ${data.period.timezone}`,
        `${format.date(data.period.from)} – ${format.date(data.period.to)} · days in ${data.period.timezone}`,
      )}
    >
      <TimeBarChart
        caption={t("일별 비용", "Cost per day")}
        buckets={data.by_day.map((row) => row.day)}
        series={[
          {
            id: "cost",
            label: t("비용", "Cost"),
            values: data.by_day.map((row) => row.cost_krw),
            paint: slotPaint(1),
          },
        ]}
        format={(value) => format.krw(value)}
        formatAxis={(value) => `₩${format.compact(value)}`}
        bucketLabel={(day) => shortDay(day)}
      />
    </SectionCard>
  );
}

function CostByModel({ data }: { data: ConsoleUsage }) {
  const t = useT();
  const format = useLocaleFormat();
  const total = data.totals.cost_krw;
  const ranked = [...data.by_model].sort((left, right) => right.cost_krw - left.cost_krw);
  const columns: ConsoleColumn<ConsoleUsageModel>[] = [
    {
      id: "model",
      header: t("모델", "Model"),
      rowHeader: true,
      sortValue: (row) => row.model,
      cell: (row) => <ModelName model={row.model} provider={row.provider} />,
    },
    {
      id: "cost",
      header: t("비용", "Cost"),
      numeric: true,
      sortValue: (row) => row.cost_krw,
      cell: (row) => format.krw(row.cost_krw),
    },
    {
      id: "share",
      header: t("비중", "Share"),
      numeric: true,
      sortValue: (row) => row.cost_krw,
      cell: (row) => format.percent(shareOf(row.cost_krw, total)),
    },
    {
      id: "requests",
      header: t("요청", "Requests"),
      numeric: true,
      sortValue: (row) => row.requests,
      cell: (row) => format.number(row.requests),
    },
    {
      id: "price",
      header: t("입력·출력 단가 (1M 토큰)", "Input · output / 1M tokens"),
      numeric: true,
      cell: (row) => <UnitPrice price={row.price} kind="io" />,
    },
    {
      id: "cached_price",
      header: t("캐시 단가 (1M 토큰)", "Cached / 1M tokens"),
      numeric: true,
      cell: (row) => (row.price ? <UnitPrice price={row.price} kind="cached" /> : "—"),
    },
  ];
  return (
    <SectionCard title={t("모델별 비용", "Cost by model")}>
      {ranked.length > 0 ? (
        <RankedBars
          label={t("모델별 비용 순위", "Models ranked by cost")}
          items={ranked.slice(0, 8).map((row, index) => ({
            id: row.model,
            label: row.model,
            value: row.cost_krw,
            display: format.krw(row.cost_krw),
            detail:
              row.price === null
                ? t("단가 미등록", "No price")
                : format.percent(shareOf(row.cost_krw, total)),
            paint: slotPaint(index + 1),
          }))}
        />
      ) : null}
      <ConsoleTable
        caption={t("모델별 비용과 단가", "Cost and unit price by model")}
        columns={columns}
        rows={data.by_model}
        rowKey={(row) => row.model}
        initialSort={{ id: "cost", direction: "desc" }}
        empty={t("이 조건에 해당하는 모델이 없습니다.", "No model matches these filters.")}
      />
    </SectionCard>
  );
}

function CostByKey({ rows, total }: { rows: readonly ConsoleUsageKey[]; total: number }) {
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
      id: "cost",
      header: t("비용", "Cost"),
      numeric: true,
      sortValue: (row) => row.cost_krw,
      cell: (row) => format.krw(row.cost_krw),
    },
    {
      id: "share",
      header: t("비중", "Share"),
      numeric: true,
      sortValue: (row) => row.cost_krw,
      cell: (row) => format.percent(shareOf(row.cost_krw, total)),
    },
    {
      id: "requests",
      header: t("요청", "Requests"),
      numeric: true,
      sortValue: (row) => row.requests,
      cell: (row) => format.number(row.requests),
    },
    {
      id: "last_used",
      header: t("마지막 사용", "Last used"),
      sortValue: (row) => row.last_used_at,
      cell: (row) => <span className="console-nowrap">{format.dateTime(row.last_used_at)}</span>,
    },
  ];
  return (
    <SectionCard title={t("키별 비용", "Cost by key")}>
      <ConsoleTable
        caption={t("키별 비용", "Cost by key")}
        columns={columns}
        rows={rows}
        rowKey={(row) => row.key_id}
        initialSort={{ id: "cost", direction: "desc" }}
        empty={t("이 조건에 해당하는 키가 없습니다.", "No key matches these filters.")}
      />
    </SectionCard>
  );
}
