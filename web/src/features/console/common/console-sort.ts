import type { ReactNode } from "react";

export interface ConsoleColumn<Row> {
  id: string;
  header: string;
  cell: (row: Row) => ReactNode;
  /** Numbers align to the trailing edge. */
  numeric?: boolean;
  /** Makes the column sortable by this value. */
  sortValue?: (row: Row) => number | string;
  /** The column that names the row; rendered as its row header. */
  rowHeader?: boolean;
}

export interface ConsoleSort {
  id: string;
  direction: "asc" | "desc";
}

export function sortRows<Row>(
  rows: readonly Row[],
  columns: ReadonlyArray<ConsoleColumn<Row>>,
  sort: ConsoleSort | undefined,
): Row[] {
  const column = sort ? columns.find((candidate) => candidate.id === sort.id) : undefined;
  const value = column?.sortValue;
  if (!sort || !value) return [...rows];
  const sign = sort.direction === "asc" ? 1 : -1;
  return [...rows].sort((left, right) => {
    const a = value(left);
    const b = value(right);
    const order = typeof a === "number" && typeof b === "number" ? a - b : String(a).localeCompare(String(b));
    return order * sign;
  });
}
