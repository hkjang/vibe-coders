import type { ReactNode } from "react";

import { meterTone } from "./format";

interface MeterProps {
  /** What is measured, e.g. "토큰". */
  label: string;
  /** Used / limit as a ratio; the bar is clamped to 0–100%. */
  ratio: number;
  /** "1.2M / 5M" — the same information as text. */
  valueText: string;
  /** Read after the value, e.g. "24%". */
  detail?: ReactNode;
}

/** A used/limit bar. The numbers are always written out next to it. */
export function Meter({ label, ratio, valueText, detail }: MeterProps): React.JSX.Element {
  const safe = Number.isFinite(ratio) ? Math.max(0, ratio) : 0;
  const percent = Math.min(100, Math.round(safe * 100));
  return (
    <div className="console-meter" data-tone={meterTone(safe)}>
      <div className="console-meter-head">
        <span className="console-meter-label">{label}</span>
        <span className="console-meter-value">
          {valueText}
          {detail ? <small>{detail}</small> : null}
        </span>
      </div>
      <div
        className="console-meter-track"
        role="meter"
        aria-valuemin={0}
        aria-valuemax={100}
        aria-valuenow={percent}
        aria-valuetext={valueText}
        aria-label={label}
      >
        <span className="console-meter-fill" style={{ width: `${percent}%` }} />
      </div>
    </div>
  );
}
