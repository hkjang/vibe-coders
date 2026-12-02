import type { ReactNode } from "react";

import { StatCard, type StatTone } from "@/shared/components/ui/StatCard";

interface ConsoleStatProps {
  label: string;
  /** The headline value, usually compact ("47.9K"); "—" while unknown. */
  value: string;
  /** The exact value, shown on hover and read by assistive technology. */
  exact?: string;
  hint?: ReactNode;
  tone?: StatTone;
}

/** One number of a stat row. A compact value keeps its exact form one hover away. */
export function ConsoleStat({ label, value, exact, hint, tone }: ConsoleStatProps): React.JSX.Element {
  return (
    <StatCard
      className="console-stat"
      label={label}
      tone={tone}
      hint={hint}
      value={
        exact && exact !== value ? (
          <span title={exact}>
            {value}
            <span className="sr-only"> ({exact})</span>
          </span>
        ) : (
          value
        )
      }
    />
  );
}
