import { useSearchState } from "@/shared/hooks/use-search-state";

import { useConsoleUsageQuery } from "./use-console-queries";

export const periodDays = [7, 30, 90] as const;
export type PeriodDays = (typeof periodDays)[number];
export const defaultPeriodDays: PeriodDays = 30;

/** The period of the URL (`days`); anything but 7, 30 or 90 reads as 30. */
export function parsePeriodDays(value: string | null): PeriodDays {
  const parsed = Number(value);
  return periodDays.find((days) => days === parsed) ?? defaultPeriodDays;
}

/** A filter value of the URL: trimmed, bounded, never longer than the API accepts. */
export function parseFilterValue(value: string | null, max: number): string {
  const text = value?.trim() ?? "";
  return text.length > 0 && text.length <= max ? text : "";
}

/**
 * URL parameter of the key filter. It is the key's identifier, never its secret:
 * the route guard strips any parameter named `key`, and lets `api_key_id` through
 * only in this identifier form.
 */
export const keyParam = "api_key_id";

export function parseKeyId(value: string | null): string {
  const text = parseFilterValue(value, 128);
  return /^[a-z0-9._:-]+$/iu.test(text) ? text : "";
}

export interface ConsoleFilters {
  days: PeriodDays;
  model: string;
  key: string;
  setDays: (days: PeriodDays) => void;
  setModel: (model: string) => void;
  setKey: (key: string) => void;
}

/** Period, model and key of the usage and cost screens, kept in the URL (`days`, `model`, `api_key_id`). */
export function useConsoleFilters(): ConsoleFilters {
  const [params, update] = useSearchState();
  return {
    days: parsePeriodDays(params.get("days")),
    model: parseFilterValue(params.get("model"), 160),
    key: parseKeyId(params.get(keyParam)),
    setDays: (days) => update({ days: days === defaultPeriodDays ? undefined : days }),
    setModel: (model) => update({ model }),
    setKey: (key) => update({ [keyParam]: key }),
  };
}

export interface FilterOption {
  value: string;
  label: string;
}

export interface ConsoleFilterOptions {
  models: FilterOption[];
  keys: FilterOption[];
}

/**
 * The models and keys the user can filter by: the ones with usage in the period.
 * It is the unfiltered read of the period, so the usage and cost screens share it
 * with their own unfiltered view.
 */
export function useConsoleFilterOptions(days: number): ConsoleFilterOptions {
  const { data } = useConsoleUsageQuery({ days });
  return {
    models: (data?.by_model ?? []).map((row) => ({ value: row.model, label: row.model })),
    keys: (data?.by_key ?? []).map((row) => ({
      value: row.key_id,
      label: row.name ? (row.prefix ? `${row.name} (${row.prefix}…)` : row.name) : row.prefix || row.key_id,
    })),
  };
}
