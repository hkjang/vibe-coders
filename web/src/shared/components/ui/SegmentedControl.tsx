import type { ReactNode } from "react";

import { cn } from "@/shared/utils/cn";

export interface SegmentedOption<Value extends string> {
  value: Value;
  label: ReactNode;
  /** Accessible name when `label` is an icon or an abbreviation. */
  ariaLabel?: string;
}

interface SegmentedControlProps<Value extends string> {
  /** Names the group for assistive technology. */
  label: string;
  options: ReadonlyArray<SegmentedOption<Value>>;
  value: Value;
  onChange: (value: Value) => void;
  className?: string;
}

/** A short list of exclusive choices shown side by side; each choice is a toggle button. */
export function SegmentedControl<Value extends string>({
  label,
  options,
  value,
  onChange,
  className,
}: SegmentedControlProps<Value>): React.JSX.Element {
  return (
    <div className={cn("segmented", className)} role="group" aria-label={label}>
      {options.map((option) => (
        <button
          key={option.value}
          type="button"
          className="segmented-option"
          aria-pressed={option.value === value}
          aria-label={option.ariaLabel}
          title={option.ariaLabel}
          onClick={() => {
            if (option.value !== value) onChange(option.value);
          }}
        >
          {option.label}
        </button>
      ))}
    </div>
  );
}
