import { useState } from "react";

import { ConsoleCopyButton } from "@/features/console/common/ConsoleCopyButton";
import { ConsolePage } from "@/features/console/common/ConsolePage";
import { ConsoleQuery } from "@/features/console/common/ConsoleQuery";
import { ConsoleStat } from "@/features/console/common/ConsoleStat";
import { ConsoleTable, type ConsoleColumn } from "@/features/console/common/ConsoleTable";
import { formatBytes, formatLimit, shortHour } from "@/features/console/common/format";
import { Meter } from "@/features/console/common/Meter";
import { KeyName } from "@/features/console/common/model-columns";
import { TimeBarChart } from "@/features/console/common/TimeBarChart";
import { useConsoleRateLimitsQuery } from "@/features/console/common/use-console-queries";
import { slotPaint } from "@/features/insights/charts/palette";
import type { ConsoleRateLimits } from "@/shared/api/domains/console-usage";
import { InlineNotice } from "@/shared/components/ui/InlineNotice";
import { KeyValueList } from "@/shared/components/ui/KeyValueList";
import { SectionCard } from "@/shared/components/ui/SectionCard";
import { SegmentedControl } from "@/shared/components/ui/SegmentedControl";
import { StatGrid } from "@/shared/components/ui/StatCard";
import { useLocaleFormat, useT } from "@/shared/i18n";

import { retryExample } from "./retry-example";

export function RateLimitsPage(): React.JSX.Element {
  const t = useT();
  return (
    <ConsolePage
      featureId="my.rate_limits"
      title={t("속도 제한", "Rate limits")}
      description={t(
        "키 하나가 1분 동안 보낼 수 있는 요청과 토큰, 요청 크기 제한, 그리고 내가 실제로 쓴 최대치입니다.",
        "How many requests and tokens one key may send per minute, request size limits, and the peaks you actually reached.",
      )}
    >
      <RateLimitsContent />
    </ConsolePage>
  );
}

function RateLimitsContent(): React.JSX.Element {
  const t = useT();
  const format = useLocaleFormat();
  const rateLimits = useConsoleRateLimitsQuery();
  return (
    <ConsoleQuery query={rateLimits} label={t("속도 제한", "rate limits")}>
      {(data) => (
        <div className="console-stack">
          <LimitStats data={data} />
          {data.limits.rpm_source !== "default" || data.limits.tpm_source !== "default" || data.user_cap ? (
            <InlineNotice
              tone="info"
              title={t(
                "관리자가 내 계정에 정한 한도가 있습니다.",
                "An administrator set limits for your account.",
              )}
            >
              {data.user_cap
                ? t(
                    `내 모든 키를 합쳐 분당 ${formatLimit(data.user_cap.rpm, format, t)} 요청 · ${formatLimit(data.user_cap.tpm, format, t)} 토큰까지 보낼 수 있습니다. 지금 ${format.number(data.user_cap.current_rpm)} 요청 · ${format.number(data.user_cap.current_tpm)} 토큰.`,
                    `All of your keys together may send ${formatLimit(data.user_cap.rpm, format, t)} requests and ${formatLimit(data.user_cap.tpm, format, t)} tokens per minute. Now ${format.number(data.user_cap.current_rpm)} requests and ${format.number(data.user_cap.current_tpm)} tokens.`,
                  )
                : t(
                    "아래 한도는 기본값 대신 내 계정에 정해진 값입니다.",
                    "The limits below are set for your account instead of the default.",
                  )}
            </InlineNotice>
          ) : null}
          {!data.limits.enabled && !data.keys.some((key) => (key.rpm ?? 0) > 0 || (key.tpm ?? 0) > 0) ? (
            <InlineNotice tone="info" title={t("속도 제한이 꺼져 있습니다.", "Rate limits are off.")}>
              {t(
                "지금은 분당 요청·토큰 한도가 없습니다. 관리자가 켜면 한도와 남은 양이 여기에 나타납니다.",
                "There is no per-minute request or token limit right now. When an administrator turns it on, the limits appear here.",
              )}
            </InlineNotice>
          ) : null}
          <RequestLimits data={data} />
          <KeyUsage data={data} />
          <ObservedChart data={data} />
          <ThrottleGuide data={data} />
        </div>
      )}
    </ConsoleQuery>
  );
}

function LimitStats({ data }: { data: ConsoleRateLimits }) {
  const t = useT();
  const format = useLocaleFormat();
  const { limits, observed, throttled } = data;
  return (
    <StatGrid label={t("현재 한도와 관측치", "Current limits and observed peaks")}>
      <ConsoleStat
        label={t("분당 요청 한도 (RPM)", "Requests per minute (RPM)")}
        value={formatLimit(limits.rpm, format, t)}
        hint={t(
          `관측 최대 ${format.number(observed.peak_rpm)}`,
          `Observed peak ${format.number(observed.peak_rpm)}`,
        )}
      />
      <ConsoleStat
        label={t("분당 토큰 한도 (TPM)", "Tokens per minute (TPM)")}
        value={formatLimit(limits.tpm, format, t)}
        hint={t(
          `관측 최대 ${format.number(observed.peak_tpm)}`,
          `Observed peak ${format.number(observed.peak_tpm)}`,
        )}
      />
      <ConsoleStat
        label={t("최근 24시간 429", "429s in the last 24 hours")}
        value={format.number(throttled.last_24h)}
        tone={throttled.last_24h > 0 ? "warning" : "default"}
      />
      <ConsoleStat
        label={t("최근 7일 429", "429s in the last 7 days")}
        value={format.number(throttled.last_7d)}
        tone={throttled.last_7d > 0 ? "warning" : "default"}
      />
    </StatGrid>
  );
}

function RequestLimits({ data }: { data: ConsoleRateLimits }) {
  const t = useT();
  const format = useLocaleFormat();
  const { request } = data;
  return (
    <SectionCard
      title={t("요청 크기 제한", "Request size limits")}
      description={t("요청 한 건에 적용됩니다.", "These apply to a single request.")}
    >
      <KeyValueList
        columns={3}
        items={[
          {
            label: t("요청 본문 크기", "Request body size"),
            value:
              request.max_request_bytes > 0
                ? formatBytes(request.max_request_bytes, format)
                : t("제한 없음", "Unlimited"),
          },
          { label: t("메시지 수", "Messages"), value: formatLimit(request.max_messages, format, t) },
          {
            label: t("최대 출력 토큰", "Max output tokens"),
            value: formatLimit(request.max_output_tokens, format, t),
          },
        ]}
      />
    </SectionCard>
  );
}

type RateKey = ConsoleRateLimits["keys"][number];

function KeyUsage({ data }: { data: ConsoleRateLimits }) {
  const t = useT();
  const format = useLocaleFormat();
  const { limits } = data;
  // A key's own limit when the server reports one (an override), else the caller's.
  const keyLimit = (own: number | null, fallback: number): number => own ?? fallback;
  const usage = (current: number, limit: number, label: string) =>
    limit > 0 ? (
      <Meter
        label={label}
        ratio={current / limit}
        valueText={`${format.number(current)} / ${format.number(limit)}`}
      />
    ) : (
      format.number(current)
    );
  const columns: ConsoleColumn<RateKey>[] = [
    {
      id: "key",
      header: t("API 키", "API key"),
      rowHeader: true,
      cell: (row) => <KeyName name={row.name} prefix={row.prefix} />,
    },
    {
      id: "rpm",
      header: t("지금 분당 요청", "Requests this minute"),
      numeric: !data.keys.some((row) => keyLimit(row.rpm, limits.rpm) > 0),
      cell: (row) =>
        usage(
          row.current_rpm,
          keyLimit(row.rpm, limits.rpm),
          t(`${row.name || row.key_id} 분당 요청`, `${row.name || row.key_id} requests per minute`),
        ),
    },
    {
      id: "tpm",
      header: t("지금 분당 토큰", "Tokens this minute"),
      numeric: !data.keys.some((row) => keyLimit(row.tpm, limits.tpm) > 0),
      cell: (row) =>
        usage(
          row.current_tpm,
          keyLimit(row.tpm, limits.tpm),
          t(`${row.name || row.key_id} 분당 토큰`, `${row.name || row.key_id} tokens per minute`),
        ),
    },
  ];
  return (
    <SectionCard
      title={t("키별 현재 사용량", "Current usage per key")}
      description={t("방금 1분 동안의 사용량입니다.", "Usage over the minute that just passed.")}
    >
      <ConsoleTable
        caption={t("키별 현재 사용량", "Current usage per key")}
        columns={columns}
        rows={data.keys}
        rowKey={(row) => row.key_id}
        empty={t("활성 API 키가 없습니다.", "You have no active API key.")}
      />
    </SectionCard>
  );
}

type PeakMetric = "peak_rpm" | "peak_tpm";

function ObservedChart({ data }: { data: ConsoleRateLimits }) {
  const t = useT();
  const format = useLocaleFormat();
  const [metric, setMetric] = useState<PeakMetric>("peak_rpm");
  const { observed, limits } = data;
  const caption =
    metric === "peak_rpm"
      ? t("시간대별 최대 분당 요청", "Peak requests per minute, by hour")
      : t("시간대별 최대 분당 토큰", "Peak tokens per minute, by hour");
  const limit = metric === "peak_rpm" ? limits.rpm : limits.tpm;
  return (
    <SectionCard
      title={caption}
      description={
        observed.peak_at
          ? t(
              `최근 ${observed.window_hours}시간 · 가장 높았던 때 ${format.dateTime(observed.peak_at)}`,
              `Last ${observed.window_hours} hours · highest at ${format.dateTime(observed.peak_at)}`,
            )
          : t(`최근 ${observed.window_hours}시간`, `Last ${observed.window_hours} hours`)
      }
      actions={
        <SegmentedControl
          label={t("그래프 지표", "Chart metric")}
          value={metric}
          onChange={setMetric}
          options={[
            { value: "peak_rpm", label: "RPM", ariaLabel: t("분당 요청", "Requests per minute") },
            { value: "peak_tpm", label: "TPM", ariaLabel: t("분당 토큰", "Tokens per minute") },
          ]}
        />
      }
    >
      {observed.by_hour.some((row) => row.requests > 0) ? (
        <TimeBarChart
          caption={caption}
          buckets={observed.by_hour.map((row) => row.hour)}
          series={[
            {
              id: metric,
              label: caption,
              values: observed.by_hour.map((row) => row[metric]),
              paint: slotPaint(metric === "peak_rpm" ? 3 : 7),
            },
          ]}
          format={(value) => format.number(value)}
          formatAxis={(value) => format.compact(value)}
          bucketLabel={(hour) => shortHour(hour, t)}
          reference={
            limits.enabled && limit > 0
              ? { value: limit, label: t(`한도 ${format.number(limit)}`, `Limit ${format.number(limit)}`) }
              : undefined
          }
        />
      ) : (
        <p className="console-note" role="status">
          {t(
            "이 기간에 보낸 요청이 없어 관측치가 없습니다.",
            "No requests in this window, so there is nothing observed.",
          )}
        </p>
      )}
    </SectionCard>
  );
}

function ThrottleGuide({ data }: { data: ConsoleRateLimits }) {
  const t = useT();
  const example = retryExample;
  return (
    <SectionCard
      title={t("한도를 넘으면", "When you exceed a limit")}
      description={t(
        "응답은 429이고 오류 코드는 rate_limit_exceeded 입니다. Retry-After 헤더가 몇 초 뒤에 다시 보낼 수 있는지 알려 줍니다.",
        "The response is 429 with the error code rate_limit_exceeded. The Retry-After header says how many seconds to wait.",
      )}
    >
      <dl className="console-headers">
        <div>
          <dt className="mono">x-ratelimit-limit-requests</dt>
          <dd>{t("1분 동안 보낼 수 있는 요청 수", "Requests allowed per minute")}</dd>
        </div>
        <div>
          <dt className="mono">x-ratelimit-remaining-requests</dt>
          <dd>{t("이번 1분에 남은 요청 수", "Requests left in the current minute")}</dd>
        </div>
        <div>
          <dt className="mono">x-ratelimit-reset-requests</dt>
          <dd>{t("한도가 다시 채워질 때까지 남은 시간", "Time until the limit is replenished")}</dd>
        </div>
        <div>
          <dt className="mono">x-ratelimit-*-tokens</dt>
          <dd>
            {data.limits.tpm > 0
              ? t("토큰 한도에 대한 같은 세 값", "The same three values for the token limit")
              : t(
                  "토큰 한도가 켜져 있을 때만 붙는 같은 세 값",
                  "The same three values for tokens, sent only while a token limit is on",
                )}
          </dd>
        </div>
      </dl>
      <p className="console-note">
        {t(
          "서버 인스턴스가 여러 대면 인스턴스마다 따로 셉니다. 남은 값은 참고용으로 쓰고, 429를 받으면 Retry-After 만큼 기다리세요.",
          "With several server instances, each counts separately. Treat the remaining values as a hint, and wait for Retry-After when you get a 429.",
        )}
      </p>
      <div className="console-code">
        <div className="console-code-head">
          <span>{t("재시도 예제 (Python)", "Retry example (Python)")}</span>
          <ConsoleCopyButton value={example} label={t("예제 복사", "Copy example")} />
        </div>
        <pre tabIndex={0} aria-label={t("재시도 예제 코드", "Retry example code")}>
          <code>{example}</code>
        </pre>
      </div>
    </SectionCard>
  );
}
