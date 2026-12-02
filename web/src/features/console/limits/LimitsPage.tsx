import { ConsolePage } from "@/features/console/common/ConsolePage";
import { ConsoleQuery } from "@/features/console/common/ConsoleQuery";
import { ConsoleStat } from "@/features/console/common/ConsoleStat";
import { ConsoleTable, type ConsoleColumn } from "@/features/console/common/ConsoleTable";
import { Meter } from "@/features/console/common/Meter";
import { KeyName } from "@/features/console/common/model-columns";
import { useConsoleLimitsQuery } from "@/features/console/common/use-console-queries";
import type {
  ConsoleLimitKey,
  ConsoleLimits,
  ConsoleQuota,
  ConsoleTeamBudget,
} from "@/shared/api/domains/console-usage";
import { Badge } from "@/shared/components/ui/Badge";
import { ConsoleEmpty } from "@/features/console/common/ConsoleEmpty";
import { SectionCard } from "@/shared/components/ui/SectionCard";
import { StatGrid } from "@/shared/components/ui/StatCard";
import { useLocaleFormat, useT } from "@/shared/i18n";

import { blockReasonLabel, hasAnyLimit, quotaPeriodLabel, quotaScopeLabel } from "./limits-model";

export function LimitsPage(): React.JSX.Element {
  const t = useT();
  return (
    <ConsolePage
      featureId="my.spend_limits"
      title={t("지출 한도", "Spend limits")}
      description={t(
        "나에게 적용되는 한도와 예산, 그리고 지금까지 쓴 양입니다. 한도는 관리자가 설정합니다.",
        "The limits and budgets that apply to you, and how much is used. Limits are set by an administrator.",
      )}
    >
      <LimitsContent />
    </ConsolePage>
  );
}

function LimitsContent(): React.JSX.Element {
  const t = useT();
  const limits = useConsoleLimitsQuery();
  return (
    <ConsoleQuery query={limits} label={t("지출 한도", "spend limits")}>
      {(data) => (
        <div className="console-stack">
          <MonthStats data={data} />
          {hasAnyLimit(data) ? (
            <>
              {data.quotas.length > 0 ? <Quotas rows={data.quotas} /> : null}
              {data.team_budgets.length > 0 ? <TeamBudgets rows={data.team_budgets} /> : null}
            </>
          ) : (
            <ConsoleEmpty
              title={t("설정된 한도 없음", "No limits configured")}
              description={t(
                "지금은 나에게 적용되는 사용량 한도나 팀 예산이 없습니다. 한도는 관리자가 전체·팀·키 단위로 설정하며, 설정되면 사용량과 초기화 시각이 여기에 나타납니다.",
                "No usage limit or team budget applies to you right now. An administrator sets limits for everyone, for a team or for a key; once set, usage and reset times appear here.",
              )}
            />
          )}
          {data.keys.length > 0 ? <KeyLimits rows={data.keys} /> : null}
          <Blocked data={data} />
        </div>
      )}
    </ConsoleQuery>
  );
}

function MonthStats({ data }: { data: ConsoleLimits }) {
  const t = useT();
  const format = useLocaleFormat();
  const { month } = data;
  return (
    <StatGrid label={t("이번 달", "This month")}>
      <ConsoleStat
        label={t("이번 달 지출", "Spent this month")}
        value={format.krw(month.spent_krw)}
        hint={
          month.days_in_month > 0
            ? t(
                `${month.days_in_month}일 중 ${month.day_of_month}일째 · ${data.timezone}`,
                `Day ${month.day_of_month} of ${month.days_in_month} · ${data.timezone}`,
              )
            : undefined
        }
      />
      <ConsoleStat
        label={t("월말 예상", "Projected for the month")}
        value={format.krw(month.projected_krw)}
        hint={t("지금까지의 일 평균으로 계산", "From the daily average so far")}
      />
      <ConsoleStat label={t("이번 달 요청", "Requests this month")} value={format.number(month.requests)} />
      <ConsoleStat
        label={t("최근 30일 차단", "Blocked in the last 30 days")}
        value={format.number(data.blocked.last_30d)}
        tone={data.blocked.last_30d > 0 ? "warning" : "default"}
      />
    </StatGrid>
  );
}

function Quotas({ rows }: { rows: readonly ConsoleQuota[] }) {
  const t = useT();
  const format = useLocaleFormat();
  return (
    <SectionCard
      title={t("사용량 한도", "Usage limits")}
      description={t(
        "토큰과 금액 중 먼저 닿는 쪽이 적용됩니다.",
        "Whichever of tokens or amount is reached first applies.",
      )}
    >
      <ul className="console-quota-list">
        {rows.map((quota) => (
          <li key={quota.id} className="console-quota">
            <div className="console-quota-head">
              <strong>{quotaScopeLabel(quota, t)}</strong>
              <Badge tone="muted">{quotaPeriodLabel(quota.period, t)}</Badge>
              {quota.enforced ? null : (
                <Badge
                  tone="info"
                  title={t("넘어도 차단하지 않고 알리기만 합니다.", "Going over is reported, not blocked.")}
                >
                  {t("알림만", "Alert only")}
                </Badge>
              )}
              {quota.ratio >= 1 ? <Badge tone="danger">{t("한도 도달", "Limit reached")}</Badge> : null}
            </div>
            {quota.limit_tokens > 0 ? (
              <Meter
                label={t("토큰", "Tokens")}
                ratio={quota.used_tokens / quota.limit_tokens}
                valueText={`${format.number(quota.used_tokens)} / ${format.number(quota.limit_tokens)}`}
                detail={format.percent(quota.used_tokens / quota.limit_tokens, 0)}
              />
            ) : null}
            {quota.limit_krw > 0 ? (
              <Meter
                label={t("금액", "Amount")}
                ratio={quota.used_krw / quota.limit_krw}
                valueText={`${format.krw(quota.used_krw)} / ${format.krw(quota.limit_krw)}`}
                detail={format.percent(quota.used_krw / quota.limit_krw, 0)}
              />
            ) : null}
            {quota.resets_at ? (
              <p className="console-note">
                {t(
                  `${format.dateTime(quota.resets_at)}에 초기화`,
                  `Resets ${format.dateTime(quota.resets_at)}`,
                )}
              </p>
            ) : null}
          </li>
        ))}
      </ul>
    </SectionCard>
  );
}

function TeamBudgets({ rows }: { rows: readonly ConsoleTeamBudget[] }) {
  const t = useT();
  const format = useLocaleFormat();
  return (
    <SectionCard
      title={t("팀 예산", "Team budgets")}
      description={t("내가 속한 팀의 월 예산입니다.", "The monthly budget of your team.")}
    >
      <ul className="console-quota-list">
        {rows.map((budget) => (
          <li key={budget.team} className="console-quota">
            <div className="console-quota-head">
              <strong>{budget.team}</strong>
              <Badge tone="muted">{t("월간", "Monthly")}</Badge>
            </div>
            <Meter
              label={t("지출", "Spent")}
              ratio={budget.monthly_krw > 0 ? budget.spent_krw / budget.monthly_krw : budget.burn_ratio}
              valueText={`${format.krw(budget.spent_krw)} / ${format.krw(budget.monthly_krw)}`}
              detail={format.percent(
                budget.monthly_krw > 0 ? budget.spent_krw / budget.monthly_krw : budget.burn_ratio,
                0,
              )}
            />
            <p className="console-note">
              {t(
                `월말 예상 ${format.krw(budget.projected_krw)}`,
                `Projected ${format.krw(budget.projected_krw)}`,
              )}
              {budget.exhaustion_date
                ? t(
                    ` · ${format.date(budget.exhaustion_date)}에 소진 예상`,
                    ` · expected to run out on ${format.date(budget.exhaustion_date)}`,
                  )
                : null}
            </p>
          </li>
        ))}
      </ul>
    </SectionCard>
  );
}

function KeyLimits({ rows }: { rows: readonly ConsoleLimitKey[] }) {
  const t = useT();
  const format = useLocaleFormat();
  const models = (list: readonly string[], none: string) =>
    list.length > 0 ? (
      <span className="badge-list">
        {list.map((model) => (
          <Badge key={model}>{model}</Badge>
        ))}
      </span>
    ) : (
      none
    );
  const columns: ConsoleColumn<ConsoleLimitKey>[] = [
    {
      id: "key",
      header: t("API 키", "API key"),
      rowHeader: true,
      sortValue: (row) => row.name,
      cell: (row) => <KeyName name={row.name} prefix={row.prefix} />,
    },
    {
      id: "ceiling",
      header: t("요청당 비용 상한", "Cost ceiling per request"),
      numeric: true,
      sortValue: (row) => row.budget_limit_krw,
      cell: (row) =>
        row.budget_limit_krw > 0 ? format.krw(row.budget_limit_krw) : t("제한 없음", "Unlimited"),
    },
    {
      id: "allowed",
      header: t("허용 모델", "Allowed models"),
      cell: (row) => models(row.allowed_models, t("모든 모델", "All models")),
    },
    {
      id: "denied",
      header: t("차단 모델", "Denied models"),
      cell: (row) => models(row.denied_models, "—"),
    },
    {
      id: "expires",
      header: t("만료", "Expires"),
      sortValue: (row) => row.expires_at,
      cell: (row) => (
        <span className="console-nowrap">
          {row.expires_at ? format.date(row.expires_at) : t("만료 없음", "Never")}
        </span>
      ),
    },
  ];
  return (
    <SectionCard title={t("키별 제한", "Limits per key")}>
      <ConsoleTable
        caption={t("키별 제한", "Limits per key")}
        columns={columns}
        rows={rows}
        rowKey={(row) => row.key_id}
      />
    </SectionCard>
  );
}

function Blocked({ data }: { data: ConsoleLimits }) {
  const t = useT();
  const format = useLocaleFormat();
  const recent = data.blocked.recent;
  return (
    <SectionCard
      title={t("최근 차단", "Recent blocks")}
      description={t(
        `최근 30일 동안 한도·정책으로 차단된 요청 ${format.number(data.blocked.last_30d)}건`,
        `${format.number(data.blocked.last_30d)} request(s) blocked by a limit or policy in the last 30 days`,
      )}
    >
      {recent.length === 0 ? (
        <p className="console-note">
          {t("최근 차단된 요청이 없습니다.", "No request was blocked recently.")}
        </p>
      ) : (
        <ConsoleTable
          caption={t("최근 차단된 요청", "Recently blocked requests")}
          columns={[
            {
              id: "at",
              header: t("시각", "Time"),
              rowHeader: true,
              cell: (row) => <span className="console-nowrap">{format.dateTime(row.created_at)}</span>,
            },
            { id: "model", header: t("모델", "Model"), cell: (row) => row.model || "—" },
            { id: "reason", header: t("사유", "Reason"), cell: (row) => blockReasonLabel(row.reason, t) },
          ]}
          rows={recent.map((row, index) => ({ ...row, index }))}
          rowKey={(row) => `${row.created_at}-${row.index}`}
        />
      )}
    </SectionCard>
  );
}
