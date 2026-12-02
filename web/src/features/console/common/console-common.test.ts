import { describe, expect, it } from "vitest";

import { localeFormat } from "@/shared/i18n";

import { consoleErrorMessage } from "./console-errors";
import { sortRows, type ConsoleColumn } from "./console-sort";
import { parseFilterValue, parsePeriodDays } from "./filters";
import { usageFixture } from "./fixtures";
import {
  changeHint,
  changeRatio,
  displayName,
  formatBytes,
  formatChange,
  formatLatency,
  formatLimit,
  meterTone,
  shareOf,
  shortDay,
  shortHour,
} from "./format";
import { compactQuery } from "./use-console-queries";
import { modelDaySeries, uncachedInput } from "./usage-series";
import { AppError } from "@/shared/api/error";

const ko = (korean: string) => korean;
const en = (_: string, english: string) => english;

describe("console formatters", () => {
  it("compares with the previous period only when there is one", () => {
    expect(changeRatio(120, 100)).toBeCloseTo(0.2);
    expect(changeRatio(10, 0)).toBeNull();
    expect(formatChange(0.198, ko)).toBe("▲ 19.8%");
    expect(formatChange(-0.04, en)).toBe("▼ 4.0%");
    expect(formatChange(0, en)).toBe("No change");
    expect(formatChange(null, ko)).toBe("—");
    expect(changeHint(120, 100, en)).toBe("▲ 20.0% · vs previous period");
    expect(changeHint(120, 0, ko)).toBe("이전 기간 데이터 없음");
  });

  it("writes durations, sizes and limits without inventing a value", () => {
    expect(formatLatency(420)).toBe("420ms");
    expect(formatLatency(1830)).toBe("1.83s");
    expect(formatLatency(0)).toBe("—");
    expect(formatLatency(null)).toBe("—");
    expect(formatBytes(10_485_760, localeFormat("en"))).toBe("10 MB");
    expect(formatBytes(1536, localeFormat("en"))).toBe("1.5 KB");
    expect(formatBytes(0, localeFormat("ko"))).toBe("—");
    expect(formatLimit(0, localeFormat("ko"), ko)).toBe("제한 없음");
    expect(formatLimit(0, localeFormat("en"), en)).toBe("Unlimited");
    expect(formatLimit(60, localeFormat("en"), en)).toBe("60");
    expect(shareOf(1, 4)).toBe(0.25);
    expect(shareOf(1, 0)).toBe(0);
  });

  it("labels days and hours in Seoul time", () => {
    expect(shortDay("2026-11-03")).toBe("11/3");
    expect(shortDay("")).toBe("—");
    expect(shortHour("2026-12-02T09:00:00+09:00", ko)).toBe("12/2 09시");
    expect(shortHour("2026-12-02T00:00:00Z", en)).toBe("12/2 09:00");
    expect(shortHour("nonsense", en)).toBe("nonsense");
  });

  it("greets by name, else by the local part of the e-mail", () => {
    expect(displayName({ name: "김개발", email: "dev@example.com" })).toBe("김개발");
    expect(displayName({ name: " ", email: "dev@example.com" })).toBe("dev");
    expect(displayName(undefined)).toBe("");
  });

  it("turns a meter warning at 80% and danger at the limit", () => {
    expect(meterTone(0.5)).toBe("default");
    expect(meterTone(0.8)).toBe("warning");
    expect(meterTone(1)).toBe("danger");
  });

  it("uses compact numbers in the display language and a dash for unknown", () => {
    expect(localeFormat("en").compact(47_912)).toBe("47.9K");
    expect(localeFormat("ko").compact(47_912)).toBe("4.8만");
    expect(localeFormat("en").compact(null)).toBe("—");
    expect(localeFormat("en").percent(null)).toBe("—");
  });
});

describe("console filters", () => {
  it("reads only the periods the screens offer", () => {
    expect(parsePeriodDays("7")).toBe(7);
    expect(parsePeriodDays("90")).toBe(90);
    expect(parsePeriodDays("45")).toBe(30);
    expect(parsePeriodDays(null)).toBe(30);
  });

  it("drops a filter value the API would reject", () => {
    expect(parseFilterValue(" sample-large ", 160)).toBe("sample-large");
    expect(parseFilterValue("x".repeat(161), 160)).toBe("");
    expect(parseFilterValue(null, 160)).toBe("");
  });

  it("removes empty filters from a query", () => {
    expect(compactQuery({ days: 30, model: "", key_id: undefined })).toEqual({ days: 30 });
  });
});

describe("console tables and series", () => {
  const columns: ConsoleColumn<{ name: string; value: number }>[] = [
    { id: "name", header: "name", cell: (row) => row.name, sortValue: (row) => row.name },
    { id: "value", header: "value", cell: (row) => row.value, sortValue: (row) => row.value },
    { id: "plain", header: "plain", cell: () => null },
  ];
  const rows = [
    { name: "b", value: 2 },
    { name: "a", value: 10 },
    { name: "c", value: 1 },
  ];

  it("sorts numbers numerically and leaves unsortable columns alone", () => {
    expect(sortRows(rows, columns, { id: "value", direction: "desc" }).map((row) => row.value)).toEqual([
      10, 2, 1,
    ]);
    expect(sortRows(rows, columns, { id: "name", direction: "asc" }).map((row) => row.name)).toEqual([
      "a",
      "b",
      "c",
    ]);
    expect(sortRows(rows, columns, { id: "plain", direction: "asc" })).toEqual(rows);
    expect(sortRows(rows, columns, undefined)).toEqual(rows);
  });

  it("builds one series per model over the days, with the rest last", () => {
    const { buckets, series } = modelDaySeries(
      {
        by_day: usageFixture.by_day,
        by_day_model: [
          { day: "2026-11-26", model: "기타", requests: 1, total_tokens: 9_999_999, cost_krw: 0 },
          ...usageFixture.by_day_model,
          { day: "1999-01-01", model: "sample-large", requests: 1, total_tokens: 5, cost_krw: 0 },
        ],
      },
      "total_tokens",
    );
    expect(buckets).toHaveLength(7);
    expect(series.map((item) => item.model)).toEqual(["sample-large", "sample-small", "기타"]);
    expect(series[0]?.values[0]).toBe(1_000_000);
    expect(series[2]?.values).toEqual([9_999_999, 0, 0, 0, 0, 0, 0]);
  });

  it("never counts cached input twice", () => {
    expect(uncachedInput({ input_tokens: 100, cached_tokens: 40 })).toBe(60);
    expect(uncachedInput({ input_tokens: 10, cached_tokens: 40 })).toBe(0);
  });
});

describe("console error messages", () => {
  it("never repeats server text", () => {
    const secret = new AppError("internal: db password=hunter2", { kind: "http", status: 500 });
    expect(consoleErrorMessage(secret, en)).toBe("Something went wrong. Try again.");
    expect(
      consoleErrorMessage(new AppError("x", { kind: "http", status: 404, code: "key_not_found" }), ko),
    ).toContain("키 필터");
    expect(consoleErrorMessage(new AppError("x", { kind: "network" }), en)).toContain("network");
    expect(consoleErrorMessage(new AppError("x", { kind: "permission", status: 403 }), en)).toContain(
      "not allowed",
    );
  });
});
