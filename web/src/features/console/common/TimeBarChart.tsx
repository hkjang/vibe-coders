import { useCallback, useState, type MouseEvent } from "react";

import { ChartLegend, PaintDefs, Swatch } from "@/features/insights/charts/chart-parts";
import { paintFill, slotPaint, type CategoryPaint } from "@/features/insights/charts/palette";
import { labelIndexes, niceMax, round2, ticks } from "@/features/insights/charts/scale";
import { useChartId } from "@/features/insights/charts/use-chart-id";
import "@/features/insights/charts/charts.css";
import { useT } from "@/shared/i18n";

export interface TimeBarSeries {
  id: string;
  label: string;
  /** One value per bucket. */
  values: readonly number[];
  /** Defaults to the palette slot of the series' position. */
  paint?: CategoryPaint;
}

interface TimeBarChartProps {
  /** Names the chart: its SVG title, its scroll region and its table. */
  caption: string;
  /** Bucket keys in time order: days or hours. */
  buckets: readonly string[];
  series: readonly TimeBarSeries[];
  format: (value: number) => string;
  /** Shorter form for the y axis; defaults to `format`. */
  formatAxis?: (value: number) => string;
  bucketLabel?: (bucket: string) => string;
  /** A horizontal line the bars are read against, such as a limit. */
  reference?: { value: number; label: string };
}

const frame = { width: 720, height: 240, padding: { top: 14, right: 14, bottom: 26, left: 56 } };

/**
 * Stacked bars over time, with the same numbers as a table. Hand-built SVG like the
 * other charts of the console; the legend and the table carry every value, so colour
 * is never the only key.
 */
export function TimeBarChart({
  caption,
  buckets,
  series,
  format,
  formatAxis = format,
  bucketLabel = (bucket) => bucket,
  reference,
}: TimeBarChartProps): React.JSX.Element {
  const t = useT();
  const id = useChartId();
  const [hover, setHover] = useState<number | undefined>(undefined);
  // On a narrow screen the chart scrolls sideways. Time runs left to right and the
  // latest days are what people look for, so the region opens at its newest end. Keyed
  // on the range, so it re-anchors when the period changes but never fights a reader
  // who has scrolled back while hovering.
  const range = `${buckets[0] ?? ""}|${buckets.at(-1) ?? ""}`;
  const anchorNewest = useCallback(
    (node: HTMLDivElement | null) => {
      if (node && range !== "|") node.scrollLeft = node.scrollWidth;
    },
    [range],
  );
  if (buckets.length === 0 || series.length === 0) {
    return (
      <p className="wi-chart-note" role="status">
        {t("표시할 추이 데이터가 없습니다.", "There is no trend data to show.")}
      </p>
    );
  }
  const painted = series.map((item, index) => ({ ...item, paint: item.paint ?? slotPaint(index + 1) }));
  const valueAt = (item: TimeBarSeries, index: number): number => {
    const value = item.values[index];
    return value !== undefined && Number.isFinite(value) && value > 0 ? value : 0;
  };
  const totals = buckets.map((_, index) => painted.reduce((sum, item) => sum + valueAt(item, index), 0));
  const maximum = niceMax(Math.max(0, ...totals, reference?.value ?? 0));
  const { width, height, padding } = frame;
  const plotWidth = width - padding.left - padding.right;
  const plotHeight = height - padding.top - padding.bottom;
  const baseline = height - padding.bottom;
  const band = plotWidth / buckets.length;
  const barWidth = Math.max(1, Math.min(28, band * 0.72));
  const center = (index: number): number => padding.left + band * (index + 0.5);
  const y = (value: number): number => baseline - (Math.max(0, value) / maximum) * plotHeight;
  const track = (event: MouseEvent<SVGSVGElement>): void => {
    const box = event.currentTarget.getBoundingClientRect();
    if (box.width <= 0) return;
    const at = ((event.clientX - box.left) / box.width) * width - padding.left;
    setHover(Math.min(buckets.length - 1, Math.max(0, Math.floor(at / band))));
  };
  const seriesTotal = (item: TimeBarSeries): number =>
    buckets.reduce((sum, _, index) => sum + valueAt(item, index), 0);
  const hoverX = hover === undefined ? 0 : center(hover);
  const hoverBucket = hover === undefined ? undefined : buckets[hover];
  const stacked = painted.length > 1;

  return (
    <figure className="wi-viz wi-chart console-chart">
      <div
        ref={anchorNewest}
        className="wi-chart-scroll"
        tabIndex={0}
        role="region"
        aria-label={t(`${caption} 그래프 영역`, `${caption} chart`)}
      >
        <div className="wi-chart-canvas wi-chart-wide">
          <svg
            viewBox={`0 0 ${width} ${height}`}
            role="img"
            aria-labelledby={`${id}-title`}
            onMouseMove={track}
            onMouseLeave={() => setHover(undefined)}
          >
            <title id={`${id}-title`}>{caption}</title>
            <PaintDefs id={id} paints={painted.map((item) => item.paint)} />
            {ticks(maximum).map((value) => (
              <g key={value}>
                <line
                  className="wi-grid-line"
                  x1={padding.left}
                  x2={width - padding.right}
                  y1={round2(y(value))}
                  y2={round2(y(value))}
                />
                <text className="wi-axis-text" x={padding.left - 6} y={round2(y(value)) + 4} textAnchor="end">
                  {formatAxis(value)}
                </text>
              </g>
            ))}
            {labelIndexes(buckets.length).map((index) => {
              // The last label would run past the plot; it ends at the edge instead.
              const last = index === buckets.length - 1 && buckets.length > 1;
              return (
                <text
                  key={index}
                  className="wi-axis-text"
                  x={last ? width - padding.right : round2(center(index))}
                  y={height - 8}
                  textAnchor={last ? "end" : "middle"}
                >
                  {bucketLabel(buckets[index] ?? "")}
                </text>
              );
            })}
            {hover !== undefined ? (
              <rect
                className="console-chart-hover"
                x={round2(padding.left + band * hover)}
                y={padding.top}
                width={round2(band)}
                height={plotHeight}
              />
            ) : null}
            {buckets.map((bucket, index) => {
              let offset = 0;
              return (
                <g key={bucket}>
                  {painted.map((item) => {
                    const value = valueAt(item, index);
                    if (value <= 0) return null;
                    const top = y(offset + value);
                    const bottom = y(offset);
                    offset += value;
                    return (
                      <rect
                        key={item.id}
                        className="wi-mark"
                        x={round2(center(index) - barWidth / 2)}
                        y={round2(top)}
                        width={round2(barWidth)}
                        height={round2(Math.max(0.5, bottom - top))}
                        style={{ fill: paintFill(item.paint, id) }}
                      />
                    );
                  })}
                </g>
              );
            })}
            {reference && reference.value > 0 ? (
              <g>
                <line
                  className="console-chart-reference"
                  x1={padding.left}
                  x2={width - padding.right}
                  y1={round2(y(reference.value))}
                  y2={round2(y(reference.value))}
                />
                <text
                  className="wi-axis-text console-chart-reference-text"
                  x={width - padding.right}
                  y={round2(y(reference.value)) - 4}
                  textAnchor="end"
                >
                  {reference.label}
                </text>
              </g>
            ) : null}
          </svg>
          {hover !== undefined && hoverBucket !== undefined ? (
            <div
              className="wi-tooltip"
              aria-hidden="true"
              style={
                hoverX > width / 2
                  ? { right: `${100 - (hoverX / width) * 100 + 2.5}%` }
                  : { left: `${(hoverX / width) * 100 + 2.5}%` }
              }
            >
              <strong>{bucketLabel(hoverBucket)}</strong>
              <ul>
                {[...painted].reverse().map((item) => (
                  <li key={item.id}>
                    <Swatch paint={item.paint} />
                    <span>{item.label}</span>
                    <span>{format(valueAt(item, hover))}</span>
                  </li>
                ))}
              </ul>
            </div>
          ) : null}
        </div>
      </div>
      {stacked ? (
        <ChartLegend
          label={t(`${caption} 범례`, `${caption} legend`)}
          entries={painted.map((item) => ({
            id: item.id,
            label: item.label,
            paint: item.paint,
            value: format(seriesTotal(item)),
          }))}
        />
      ) : null}
      <details className="wi-chart-table">
        <summary>{t("표로 보기", "View as table")}</summary>
        <div
          className="data-table-scroll"
          tabIndex={0}
          role="region"
          aria-label={t(`${caption} 표 영역`, `${caption} table`)}
        >
          <table className="data-table data-table-auto">
            <caption className="sr-only">{caption}</caption>
            <thead>
              <tr>
                <th scope="col">{t("구간", "Period")}</th>
                {painted.map((item) => (
                  <th key={item.id} scope="col" className="cell-number">
                    {item.label}
                  </th>
                ))}
                {stacked ? (
                  <th scope="col" className="cell-number">
                    {t("합계", "Total")}
                  </th>
                ) : null}
              </tr>
            </thead>
            <tbody>
              {buckets.map((bucket, index) => (
                <tr key={bucket}>
                  <th scope="row">{bucketLabel(bucket)}</th>
                  {painted.map((item) => (
                    <td key={item.id} className="cell-number">
                      {format(valueAt(item, index))}
                    </td>
                  ))}
                  {stacked ? <td className="cell-number">{format(totals[index] ?? 0)}</td> : null}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </details>
    </figure>
  );
}
