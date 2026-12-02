import type { ReactNode } from "react";
import { Link } from "react-router";

import { useAuth } from "@/app/auth/AuthProvider";
import { ConsolePage } from "@/features/console/common/ConsolePage";
import { ConsoleQuery } from "@/features/console/common/ConsoleQuery";
import { ConsoleStat } from "@/features/console/common/ConsoleStat";
import { ConsoleTable, type ConsoleColumn } from "@/features/console/common/ConsoleTable";
import { displayName } from "@/features/console/common/format";
import { ModelName, UnitPrice } from "@/features/console/common/model-columns";
import { useConsolePath } from "@/features/console/common/use-console-path";
import { useConsoleUsageQuery } from "@/features/console/common/use-console-queries";
import type { ConsoleUsage, ConsoleUsageModel } from "@/shared/api/domains/console-usage";
import { ConsoleEmpty } from "@/features/console/common/ConsoleEmpty";
import { StatGrid } from "@/shared/components/ui/StatCard";
import { useLocaleFormat, useT } from "@/shared/i18n";

import { ChartGlyph, ChatGlyph, KeyGlyph } from "./dashboard-glyphs";

const dashboardDays = 30;

export function DashboardPage(): React.JSX.Element {
  const t = useT();
  const { user } = useAuth();
  const name = displayName(user);
  return (
    <ConsolePage
      featureId="my.dashboard"
      title={name ? t(`${name}님, 환영합니다`, `Welcome, ${name}`) : t("환영합니다", "Welcome")}
      description={t(
        "최근 사용 현황을 확인하고 API 키와 플레이그라운드로 바로 시작하세요.",
        "See your recent usage and get started with API keys and the playground.",
      )}
    >
      <DashboardContent />
    </ConsolePage>
  );
}

function DashboardContent(): React.JSX.Element {
  const t = useT();
  const usage = useConsoleUsageQuery({ days: dashboardDays });
  const data = usage.data;
  const path = useConsolePath();
  const keysPath = path("my.keys");
  const needsKey = data !== undefined && !data.has_keys;
  return (
    <>
      {needsKey ? (
        <section className="console-callout" aria-labelledby="console-first-key">
          <KeyGlyph />
          <div>
            <h2 id="console-first-key">{t("먼저 API 키를 만드세요", "Create an API key first")}</h2>
            <p>
              {t(
                "키를 만들면 요청을 보낼 수 있고, 사용량과 비용이 이 화면에 나타납니다.",
                "With a key you can send requests, and your usage and cost appear here.",
              )}
            </p>
          </div>
          {keysPath ? (
            <Link className="button button-primary button-default" to={keysPath}>
              {t("API 키 만들기", "Create an API key")}
            </Link>
          ) : null}
        </section>
      ) : null}

      <section className="console-section" aria-labelledby="console-recent">
        <h2 id="console-recent">{t("최근 30일", "Last 30 days")}</h2>
        <RecentStats data={data} failed={usage.isError && data === undefined} />
      </section>

      <section className="console-section" aria-labelledby="console-start">
        <h2 id="console-start">{t("시작하기", "Get started")}</h2>
        <div className="console-start-grid">
          <StartCard
            to={keysPath}
            icon={<KeyGlyph />}
            title={t("API 키", "API keys")}
            description={t(
              "키를 발급하고 범위·교체·폐기를 관리합니다.",
              "Create keys and manage scope, rotation and revocation.",
            )}
          />
          <StartCard
            to={path("my.usage")}
            icon={<ChartGlyph />}
            title={t("사용량", "Usage")}
            description={t(
              "일별·모델별·키별 요청과 토큰을 확인합니다.",
              "See requests and tokens by day, model and key.",
            )}
          />
          <StartCard
            to={path("my.playground")}
            icon={<ChatGlyph />}
            title={t("플레이그라운드", "Playground")}
            description={t(
              "내 키의 권한 그대로 모델과 대화해 봅니다.",
              "Chat with a model using your key's permissions.",
            )}
          />
        </div>
      </section>

      <section className="console-section" aria-labelledby="console-models">
        <h2 id="console-models">{t("모델 — 최근 30일 사용량", "Models — usage in the last 30 days")}</h2>
        <ConsoleQuery
          query={usage}
          label={t("모델별 사용량", "usage by model")}
          isEmpty={(value) => value.by_model.length === 0}
          empty={
            <ConsoleEmpty
              level={3}
              title={t("최근 30일 동안 사용한 모델이 없습니다", "No model used in the last 30 days")}
              description={
                needsKey
                  ? t(
                      "API 키를 만들고 첫 요청을 보내면 여기에 모델이 나타납니다.",
                      "Create an API key and send a first request to see models here.",
                    )
                  : t(
                      "요청을 보내면 모델별 요청·토큰과 단가가 여기에 나타납니다.",
                      "Send a request to see requests, tokens and prices per model here.",
                    )
              }
            />
          }
        >
          {(value) => <ModelsTable rows={value.by_model} />}
        </ConsoleQuery>
      </section>
    </>
  );
}

function RecentStats({ data, failed }: { data: ConsoleUsage | undefined; failed: boolean }) {
  const t = useT();
  const format = useLocaleFormat();
  // Before the first result, and for a user without usage, the cards keep their
  // place and read "—": an unknown number is never shown as 0.
  const known = data !== undefined && data.has_keys;
  const totals = data?.totals;
  const value = (amount: number | undefined): string => (known ? format.compact(amount) : "—");
  const exact = (amount: number | undefined): string | undefined =>
    known ? format.number(amount) : undefined;
  return (
    <>
      <StatGrid label={t("최근 30일 요약", "Summary of the last 30 days")}>
        <ConsoleStat
          label={t("요청", "Requests")}
          value={value(totals?.requests)}
          exact={exact(totals?.requests)}
        />
        <ConsoleStat
          label={t("입력 토큰", "Input tokens")}
          value={value(totals?.input_tokens)}
          exact={exact(totals?.input_tokens)}
        />
        <ConsoleStat
          label={t("출력 토큰", "Output tokens")}
          value={value(totals?.output_tokens)}
          exact={exact(totals?.output_tokens)}
        />
        <ConsoleStat
          label={t("캐시 적중률", "Cache hit rate")}
          value={known ? format.percent(totals?.cache_hit_rate) : "—"}
          hint={
            known && totals?.cache_hit_rate === null
              ? t("입력 토큰이 없어 계산할 수 없습니다", "No input tokens to calculate from")
              : undefined
          }
        />
      </StatGrid>
      {failed ? (
        <p className="console-note" role="status">
          {t(
            "사용량을 불러오지 못해 값을 표시하지 않았습니다.",
            "Usage could not be loaded, so no values are shown.",
          )}
        </p>
      ) : null}
    </>
  );
}

function StartCard({
  to,
  icon,
  title,
  description,
}: {
  to: string | undefined;
  icon: ReactNode;
  title: string;
  description: string;
}): React.JSX.Element | null {
  if (!to) return null;
  return (
    <Link className="console-start-card" to={to}>
      <span className="console-start-icon" aria-hidden="true">
        {icon}
      </span>
      <span className="console-start-copy">
        <strong>{title}</strong>
        <span>{description}</span>
      </span>
      <span className="console-start-arrow" aria-hidden="true">
        →
      </span>
    </Link>
  );
}

function ModelsTable({ rows }: { rows: readonly ConsoleUsageModel[] }) {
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
      id: "first_used",
      header: t("처음 사용일", "First used"),
      sortValue: (row) => row.first_used_at,
      cell: (row) => <span className="console-nowrap">{format.date(row.first_used_at)}</span>,
    },
    {
      id: "requests",
      header: t("요청", "Requests"),
      numeric: true,
      sortValue: (row) => row.requests,
      cell: (row) => format.number(row.requests),
    },
    {
      id: "total_tokens",
      header: t("총 토큰", "Total tokens"),
      numeric: true,
      sortValue: (row) => row.total_tokens,
      cell: (row) => <span title={format.number(row.total_tokens)}>{format.compact(row.total_tokens)}</span>,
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
    <ConsoleTable
      caption={t("모델별 최근 30일 사용량", "Usage by model in the last 30 days")}
      columns={columns}
      rows={rows}
      rowKey={(row) => row.model}
      initialSort={{ id: "total_tokens", direction: "desc" }}
    />
  );
}
