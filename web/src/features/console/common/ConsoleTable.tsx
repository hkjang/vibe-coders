import { useState, type ReactNode } from "react";

import { useT } from "@/shared/i18n";

import { sortRows, type ConsoleColumn, type ConsoleSort } from "./console-sort";

export type { ConsoleColumn, ConsoleSort } from "./console-sort";

interface ConsoleTableProps<Row> {
  /** Names the table for assistive technology and for its scroll region. */
  caption: string;
  columns: ReadonlyArray<ConsoleColumn<Row>>;
  rows: readonly Row[];
  rowKey: (row: Row) => string;
  initialSort?: ConsoleSort;
  /** Text of the single row shown when there are no rows. */
  empty?: ReactNode;
}

/**
 * A read-only table for a short, already-aggregated list. Sorting happens in the
 * browser; a wide table scrolls inside its own region so the page never does.
 */
export function ConsoleTable<Row>({
  caption,
  columns,
  rows,
  rowKey,
  initialSort,
  empty,
}: ConsoleTableProps<Row>): React.JSX.Element {
  const t = useT();
  const [sort, setSort] = useState<ConsoleSort | undefined>(initialSort);
  const sorted = sortRows(rows, columns, sort);
  const toggle = (column: ConsoleColumn<Row>): void => {
    setSort((current) =>
      current?.id === column.id
        ? { id: column.id, direction: current.direction === "desc" ? "asc" : "desc" }
        : { id: column.id, direction: column.numeric ? "desc" : "asc" },
    );
  };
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
            {columns.map((column) => {
              const active = sort?.id === column.id ? sort.direction : undefined;
              return (
                <th
                  key={column.id}
                  scope="col"
                  className={column.numeric ? "cell-number" : undefined}
                  aria-sort={
                    column.sortValue
                      ? active === "asc"
                        ? "ascending"
                        : active === "desc"
                          ? "descending"
                          : "none"
                      : undefined
                  }
                >
                  {column.sortValue ? (
                    <button
                      type="button"
                      className="console-sort-button"
                      data-numeric={column.numeric || undefined}
                      onClick={() => toggle(column)}
                      title={t("정렬 바꾸기", "Change sorting")}
                    >
                      <span>{column.header}</span>
                      <span className="console-sort-mark" aria-hidden="true">
                        {active === "asc" ? "▲" : active === "desc" ? "▼" : "↕"}
                      </span>
                    </button>
                  ) : (
                    column.header
                  )}
                </th>
              );
            })}
          </tr>
        </thead>
        <tbody>
          {sorted.length === 0 ? (
            <tr>
              <td colSpan={columns.length} className="console-table-empty">
                {empty ?? t("표시할 항목이 없습니다.", "Nothing to show.")}
              </td>
            </tr>
          ) : (
            sorted.map((row) => (
              <tr key={rowKey(row)}>
                {columns.map((column) =>
                  column.rowHeader ? (
                    <th key={column.id} scope="row">
                      {column.cell(row)}
                    </th>
                  ) : (
                    <td key={column.id} className={column.numeric ? "cell-number" : undefined}>
                      {column.cell(row)}
                    </td>
                  ),
                )}
              </tr>
            ))
          )}
        </tbody>
      </table>
    </div>
  );
}
