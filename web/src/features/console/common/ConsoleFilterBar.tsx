import { FormField } from "@/shared/components/form/FormField";
import { SegmentedControl } from "@/shared/components/ui/SegmentedControl";
import { Select } from "@/shared/components/ui/Select";
import { useT } from "@/shared/i18n";

import {
  parsePeriodDays,
  periodDays,
  useConsoleFilterOptions,
  type ConsoleFilters,
  type FilterOption,
  type PeriodDays,
} from "./filters";

/** 7 / 30 / 90 days. */
export function PeriodSelect({
  value,
  onChange,
}: {
  value: PeriodDays;
  onChange: (days: PeriodDays) => void;
}): React.JSX.Element {
  const t = useT();
  return (
    <SegmentedControl
      label={t("기간", "Period")}
      value={String(value) as `${PeriodDays}`}
      options={periodDays.map((days) => ({
        value: String(days) as `${PeriodDays}`,
        label: t(`${days}일`, `${days}d`),
        ariaLabel: t(`최근 ${days}일`, `Last ${days} days`),
      }))}
      onChange={(next) => onChange(parsePeriodDays(next))}
    />
  );
}

function withCurrent(options: readonly FilterOption[], value: string): FilterOption[] {
  // A filter that came from a link stays selectable even when the list has not loaded it.
  return value && !options.some((option) => option.value === value)
    ? [{ value, label: value }, ...options]
    : [...options];
}

export function ModelFilter({
  value,
  options,
  onChange,
}: {
  value: string;
  options: readonly FilterOption[];
  onChange: (model: string) => void;
}): React.JSX.Element {
  const t = useT();
  return (
    <FormField label={t("모델", "Model")}>
      {(control) => (
        <Select {...control} value={value} onChange={(event) => onChange(event.target.value)}>
          <option value="">{t("모든 모델", "All models")}</option>
          {withCurrent(options, value).map((option) => (
            <option key={option.value} value={option.value}>
              {option.label}
            </option>
          ))}
        </Select>
      )}
    </FormField>
  );
}

export function KeyFilter({
  value,
  options,
  onChange,
}: {
  value: string;
  options: readonly FilterOption[];
  onChange: (key: string) => void;
}): React.JSX.Element {
  const t = useT();
  return (
    <FormField label={t("API 키", "API key")}>
      {(control) => (
        <Select {...control} value={value} onChange={(event) => onChange(event.target.value)}>
          <option value="">{t("모든 키", "All keys")}</option>
          {withCurrent(options, value).map((option) => (
            <option key={option.value} value={option.value}>
              {option.label}
            </option>
          ))}
        </Select>
      )}
    </FormField>
  );
}

/** Period + model + key in one row, as the usage and cost screens show them. */
export function ConsoleFilterBar({ filters }: { filters: ConsoleFilters }): React.JSX.Element {
  const t = useT();
  const options = useConsoleFilterOptions(filters.days);
  return (
    <div className="console-filter-bar" role="group" aria-label={t("조회 조건", "Filters")}>
      <ModelFilter value={filters.model} options={options.models} onChange={filters.setModel} />
      <KeyFilter value={filters.key} options={options.keys} onChange={filters.setKey} />
      <div className="console-filter-period">
        <PeriodSelect value={filters.days} onChange={filters.setDays} />
      </div>
    </div>
  );
}
