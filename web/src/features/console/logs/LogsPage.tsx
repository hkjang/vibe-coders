import { useRef, useState, type FormEvent } from "react";

import { MeReceiptSheet } from "@/features/access/me/MeReceiptSheet";
import { ConsolePage } from "@/features/console/common/ConsolePage";
import { ConsoleQuery } from "@/features/console/common/ConsoleQuery";
import { KeyFilter, ModelFilter } from "@/features/console/common/ConsoleFilterBar";
import { keyParam, useConsoleFilterOptions } from "@/features/console/common/filters";
import { formatLatency } from "@/features/console/common/format";
import { useConsoleLogsQuery } from "@/features/console/common/use-console-queries";
import {
  consoleLogStatuses,
  consoleMaxDays,
  type ConsoleLogRow,
  type ConsoleLogs,
} from "@/shared/api/domains/console-usage";
import { FormField } from "@/shared/components/form/FormField";
import { Badge } from "@/shared/components/ui/Badge";
import { Button } from "@/shared/components/ui/Button";
import { ConsoleEmpty } from "@/features/console/common/ConsoleEmpty";
import { Input } from "@/shared/components/ui/Input";
import { Select } from "@/shared/components/ui/Select";
import { useFileDownload } from "@/shared/hooks/use-file-download";
import { useSearchState, type SearchUpdates } from "@/shared/hooks/use-search-state";
import { useLocaleFormat, useT } from "@/shared/i18n";

import { downloadConsoleLogsCsv } from "./logs-export";
import {
  hasLogFilters,
  logFilterQuery,
  logStatus,
  logStatusLabel,
  logStatusTone,
  parseLogFilters,
  type LogFilters,
} from "./logs-model";

const pageSize = 50;

export function LogsPage(): React.JSX.Element {
  const t = useT();
  const [params] = useSearchState();
  const filters = parseLogFilters(params);
  const csv = useFileDownload("my.logs", JSON.stringify(logFilterQuery(filters)), true, null);
  return (
    <ConsolePage
      featureId="my.logs"
      title={t("로그", "Logs")}
      description={t(
        "내 키로 보낸 요청의 기록입니다. 모델·토큰·비용 같은 메타데이터만 있고 질문과 응답 원문은 없습니다.",
        "Requests sent with your keys. Metadata only — model, tokens, cost — never the prompt or the response.",
      )}
      actions={
        <Button
          onClick={() =>
            void csv.run((ownership) => downloadConsoleLogsCsv(logFilterQuery(filters), ownership), {
              successMessage: t("로그 CSV를 내려받았습니다.", "The log CSV was downloaded."),
              errorMessage: t("로그 CSV를 내려받지 못했습니다.", "The log CSV could not be downloaded."),
            })
          }
          disabled={!csv.available || csv.pending}
          title={t("현재 조건으로 최대 10,000행", "Up to 10,000 rows with the current filters")}
        >
          {csv.pending ? t("내려받는 중…", "Downloading…") : t("CSV 내려받기", "Download CSV")}
        </Button>
      }
    >
      <LogsContent filters={filters} />
    </ConsolePage>
  );
}

function LogsContent({ filters }: { filters: LogFilters }): React.JSX.Element {
  const t = useT();
  const [params, update] = useSearchState();
  const cursor = (params.get("cursor") ?? "").slice(0, 512);
  const receipt = params.get("receipt") ?? "";
  // Cursors of the pages before this one, so "이전" works without a server round trip
  // for a cursor the API does not hand out. A reloaded page starts a new trail.
  const [trail, setTrail] = useState<string[]>([]);
  const receiptTrigger = useRef<HTMLElement | null>(null);
  const logs = useConsoleLogsQuery({ ...logFilterQuery(filters), limit: pageSize, cursor });
  const setFilters = (updates: SearchUpdates): void => {
    setTrail([]);
    update({ ...updates, cursor: undefined });
  };
  const filtered = hasLogFilters(filters);
  return (
    <>
      <LogFilterBar key={filters.q} filters={filters} onChange={setFilters} />
      <ConsoleQuery
        query={logs}
        label={t("로그", "logs")}
        isEmpty={(data) => data.rows.length === 0 && !cursor}
        empty={
          <ConsoleEmpty
            title={
              filtered
                ? t("조건에 맞는 요청이 없습니다", "No request matches these filters")
                : t("이 기간에 보낸 요청이 없습니다", "No requests in this period")
            }
            description={
              filtered
                ? t("필터를 줄이거나 기간을 넓혀 보세요.", "Remove a filter or widen the period.")
                : t(
                    `기본으로 최근 7일을 보여 줍니다. 기간을 넓히면 최대 ${consoleMaxDays}일 전까지 볼 수 있습니다.`,
                    `The last 7 days are shown by default. Widen the period to look back up to ${consoleMaxDays} days.`,
                  )
            }
            actions={
              filtered ? (
                <Button
                  onClick={() =>
                    setFilters({
                      from: undefined,
                      to: undefined,
                      model: undefined,
                      status: undefined,
                      [keyParam]: undefined,
                      q: undefined,
                    })
                  }
                >
                  {t("필터 지우기", "Clear filters")}
                </Button>
              ) : undefined
            }
          />
        }
      >
        {(data) => (
          <div className="console-stack">
            <LogTable
              data={data}
              selected={receipt}
              onOpen={(row, trigger) => {
                receiptTrigger.current = trigger;
                update({ receipt: row.id });
              }}
            />
            <nav className="console-pager" aria-label={t("로그 페이지", "Log pages")}>
              <span className="console-note" role="status">
                {t(
                  `${data.rows.length}건 표시${cursor ? "" : " · 최신순"} · 날짜 기준 ${data.period.timezone}`,
                  `${data.rows.length} shown${cursor ? "" : " · newest first"} · days in ${data.period.timezone}`,
                )}
              </span>
              <span className="console-pager-buttons">
                <Button
                  size="small"
                  disabled={!cursor}
                  onClick={() => {
                    setTrail([]);
                    update({ cursor: undefined }, { replace: false });
                  }}
                >
                  {t("처음", "First")}
                </Button>
                <Button
                  size="small"
                  disabled={trail.length === 0}
                  onClick={() => {
                    const previous = trail.at(-1) ?? "";
                    setTrail((current) => current.slice(0, -1));
                    update({ cursor: previous || undefined }, { replace: false });
                  }}
                >
                  {t("이전", "Previous")}
                </Button>
                <Button
                  size="small"
                  disabled={!data.next_cursor || logs.isPlaceholderData}
                  onClick={() => {
                    setTrail((current) => [...current, cursor]);
                    update({ cursor: data.next_cursor }, { replace: false });
                  }}
                >
                  {t("다음", "Next")}
                </Button>
              </span>
            </nav>
          </div>
        )}
      </ConsoleQuery>
      <MeReceiptSheet
        selected={receipt}
        close={() => update({ receipt: undefined })}
        trigger={receiptTrigger}
      />
    </>
  );
}

function LogFilterBar({
  filters,
  onChange,
}: {
  filters: LogFilters;
  onChange: (updates: SearchUpdates) => void;
}) {
  const t = useT();
  const options = useConsoleFilterOptions(consoleMaxDays);
  const [draft, setDraft] = useState(filters.q);
  const submit = (event: FormEvent<HTMLFormElement>): void => {
    event.preventDefault();
    onChange({ q: draft.trim() });
  };
  return (
    <div
      className="console-filter-bar console-log-filters"
      role="group"
      aria-label={t("로그 조건", "Log filters")}
    >
      <FormField label={t("시작일", "From")}>
        {(control) => (
          <Input
            {...control}
            type="date"
            value={filters.from}
            max={filters.to || undefined}
            onChange={(event) => onChange({ from: event.target.value })}
          />
        )}
      </FormField>
      <FormField label={t("종료일", "To")}>
        {(control) => (
          <Input
            {...control}
            type="date"
            value={filters.to}
            min={filters.from || undefined}
            onChange={(event) => onChange({ to: event.target.value })}
          />
        )}
      </FormField>
      <ModelFilter value={filters.model} options={options.models} onChange={(model) => onChange({ model })} />
      <FormField label={t("상태", "Status")}>
        {(control) => (
          <Select
            {...control}
            value={filters.status}
            onChange={(event) => onChange({ status: event.target.value })}
          >
            <option value="">{t("모든 상태", "All statuses")}</option>
            {consoleLogStatuses.map((status) => (
              <option key={status} value={status}>
                {logStatusLabel(status, t)}
              </option>
            ))}
          </Select>
        )}
      </FormField>
      <KeyFilter
        value={filters.key}
        options={options.keys}
        onChange={(key) => onChange({ [keyParam]: key })}
      />
      <form className="console-log-search" role="search" onSubmit={submit}>
        <FormField label={t("요청 ID", "Request ID")}>
          {(control) => (
            <Input
              {...control}
              type="search"
              value={draft}
              maxLength={128}
              placeholder={t("ID 앞부분으로 찾기", "Starts with…")}
              autoComplete="off"
              spellCheck={false}
              onChange={(event) => setDraft(event.target.value)}
            />
          )}
        </FormField>
        <Button type="submit">{t("찾기", "Search")}</Button>
      </form>
    </div>
  );
}

function LogTable({
  data,
  selected,
  onOpen,
}: {
  data: ConsoleLogs;
  selected: string;
  onOpen: (row: ConsoleLogRow, trigger: HTMLElement) => void;
}) {
  const t = useT();
  const format = useLocaleFormat();
  const caption = t("내 요청 로그", "My request log");
  return (
    <div
      className="data-table-scroll console-table-scroll"
      tabIndex={0}
      role="region"
      aria-label={t(`${caption} 표 영역`, `${caption} table`)}
    >
      <table className="data-table data-table-auto console-table">
        <caption className="sr-only">{caption}</caption>
        <thead>
          <tr>
            <th scope="col">{t("시각", "Time")}</th>
            <th scope="col">{t("요청 ID", "Request ID")}</th>
            <th scope="col">{t("상태", "Status")}</th>
            <th scope="col">{t("모델", "Model")}</th>
            <th scope="col">{t("키", "Key")}</th>
            <th scope="col" className="cell-number">
              {t("토큰 (입력 / 출력)", "Tokens (in / out)")}
            </th>
            <th scope="col" className="cell-number">
              {t("비용", "Cost")}
            </th>
            <th scope="col" className="cell-number">
              {t("응답 시간", "Latency")}
            </th>
          </tr>
        </thead>
        <tbody>
          {data.rows.length === 0 ? (
            <tr>
              <td colSpan={8} className="console-table-empty">
                {t("이 페이지에는 요청이 없습니다.", "There are no requests on this page.")}
              </td>
            </tr>
          ) : (
            data.rows.map((row) => {
              const status = logStatus(row);
              return (
                <tr key={row.id} data-selected={row.id === selected || undefined}>
                  <td className="console-nowrap">{format.dateTime(row.created_at)}</td>
                  <th scope="row">
                    <button
                      type="button"
                      className="console-link-button mono"
                      onClick={(event) => onOpen(row, event.currentTarget)}
                      aria-label={t(`${row.id} 영수증 열기`, `Open receipt of ${row.id}`)}
                    >
                      {row.id}
                    </button>
                  </th>
                  <td>
                    <span className="console-status">
                      <Badge tone={logStatusTone[status]}>
                        {logStatusLabel(status, t)} {row.status_code || ""}
                      </Badge>
                      {row.error_code ? <small className="mono">{row.error_code}</small> : null}
                    </span>
                  </td>
                  <td>
                    <span className="console-nowrap">{row.model || "—"}</span>
                    {row.stream ? <small className="console-tag">{t("스트림", "stream")}</small> : null}
                  </td>
                  <td>{row.key_name || "—"}</td>
                  <td className="cell-number">
                    <span className="console-nowrap">
                      {format.number(row.input_tokens)} / {format.number(row.output_tokens)}
                    </span>
                    {row.cached_tokens > 0 ? (
                      <small className="console-sub">
                        {t(
                          `캐시 ${format.number(row.cached_tokens)}`,
                          `${format.number(row.cached_tokens)} cached`,
                        )}
                      </small>
                    ) : null}
                  </td>
                  <td className="cell-number">{format.krw(row.cost_krw)}</td>
                  <td className="cell-number">
                    {formatLatency(row.latency_ms)}
                    {row.first_chunk_ms > 0 ? (
                      <small className="console-sub">
                        {t(
                          `첫 토큰 ${formatLatency(row.first_chunk_ms)}`,
                          `first token ${formatLatency(row.first_chunk_ms)}`,
                        )}
                      </small>
                    ) : null}
                  </td>
                </tr>
              );
            })
          )}
        </tbody>
      </table>
    </div>
  );
}
