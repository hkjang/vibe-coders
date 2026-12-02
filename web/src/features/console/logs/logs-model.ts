import {
  consoleLogStatuses,
  type ConsoleLogRow,
  type ConsoleLogStatus,
  type ConsoleLogsExportQuery,
} from "@/shared/api/domains/console-usage";
import { keyParam, parseKeyId } from "@/features/console/common/filters";
import type { Translate } from "@/shared/i18n";

/** The filter of the log list as the URL holds it. Empty strings mean "not set". */
export interface LogFilters {
  from: string;
  to: string;
  model: string;
  status: ConsoleLogStatus | "";
  key: string;
  q: string;
}

const dayPattern = /^\d{4}-\d{2}-\d{2}$/u;

function day(value: string | null): string {
  if (!value || !dayPattern.test(value)) return "";
  return Number.isNaN(new Date(`${value}T00:00:00Z`).getTime()) ? "" : value;
}

function text(value: string | null, max: number): string {
  const trimmed = value?.trim() ?? "";
  return trimmed.length <= max ? trimmed : "";
}

/** Reads the filter from the URL; a value the API would reject is dropped, not sent. */
export function parseLogFilters(params: URLSearchParams): LogFilters {
  const status = params.get("status");
  const from = day(params.get("from"));
  const to = day(params.get("to"));
  return {
    // A reversed range cannot match anything; keep the start and drop the end.
    from,
    to: from && to && to < from ? "" : to,
    model: text(params.get("model"), 160),
    status: consoleLogStatuses.find((candidate) => candidate === status) ?? "",
    key: parseKeyId(params.get(keyParam)),
    q: text(params.get("q"), 128),
  };
}

/** The filter as the list and the CSV export send it. */
export function logFilterQuery(filters: LogFilters): ConsoleLogsExportQuery {
  return {
    ...(filters.from ? { from: filters.from } : {}),
    ...(filters.to ? { to: filters.to } : {}),
    ...(filters.model ? { model: filters.model } : {}),
    ...(filters.status ? { status: filters.status } : {}),
    ...(filters.key ? { key_id: filters.key } : {}),
    ...(filters.q ? { q: filters.q } : {}),
  };
}

export function hasLogFilters(filters: LogFilters): boolean {
  return Object.values(filters).some(Boolean);
}

/** The class of a row, by the same rule the server filters with. */
export function logStatus(row: Pick<ConsoleLogRow, "status_code">): ConsoleLogStatus {
  if (row.status_code >= 200 && row.status_code < 300) return "ok";
  if (row.status_code >= 400 && row.status_code < 500) return "blocked";
  return "error";
}

export function logStatusLabel(status: ConsoleLogStatus, t: Translate): string {
  switch (status) {
    case "ok":
      return t("성공", "OK");
    case "blocked":
      return t("차단", "Blocked");
    default:
      return t("오류", "Error");
  }
}

export const logStatusTone = { ok: "success", blocked: "warning", error: "danger" } as const;
