import type { ConsoleUsage } from "@/shared/api/domains/console-usage";

import type { TimeBarSeries } from "./TimeBarChart";

/** The `기타` row the server sums the smaller models into. */
export const otherModelId = "기타";

export interface ModelDaySeries {
  buckets: string[];
  series: Array<Omit<TimeBarSeries, "label"> & { model: string }>;
}

/**
 * `by_day_model` as one series per model over the days of `by_day`. Models are
 * ordered by their total, with the server's `기타` row last; a day a model has no
 * row for is 0.
 */
export function modelDaySeries(
  usage: Pick<ConsoleUsage, "by_day" | "by_day_model">,
  metric: "total_tokens" | "cost_krw" | "requests",
): ModelDaySeries {
  const buckets = usage.by_day.length
    ? usage.by_day.map((row) => row.day)
    : [...new Set(usage.by_day_model.map((row) => row.day))].sort();
  const position = new Map(buckets.map((day, index) => [day, index]));
  const byModel = new Map<string, number[]>();
  for (const row of usage.by_day_model) {
    const index = position.get(row.day);
    if (index === undefined) continue;
    const values = byModel.get(row.model) ?? buckets.map(() => 0);
    values[index] = (values[index] ?? 0) + row[metric];
    byModel.set(row.model, values);
  }
  const total = (values: readonly number[]): number => values.reduce((sum, value) => sum + value, 0);
  const series = [...byModel.entries()]
    .sort(([leftModel, left], [rightModel, right]) => {
      if (leftModel === otherModelId) return 1;
      if (rightModel === otherModelId) return -1;
      return total(right) - total(left) || leftModel.localeCompare(rightModel);
    })
    .map(([model, values]) => ({ id: model, model, values }));
  return { buckets, series };
}

/**
 * Input tokens split into the part served from cache and the rest. The server
 * counts cached tokens inside the input (`cache_hit_rate = cached / input`), so
 * stacking input and cached as they come would count the cached part twice.
 */
export function uncachedInput(row: { input_tokens: number; cached_tokens: number }): number {
  return Math.max(0, row.input_tokens - row.cached_tokens);
}
