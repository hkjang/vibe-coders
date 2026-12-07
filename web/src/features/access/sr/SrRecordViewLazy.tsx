import { lazy, Suspense } from "react";

import type { SrRecordViewProps } from "./SrRecordView";
import { SrStatusLine } from "./SrStatusBadge";

// The SR values and their formatting load only when a person opens them, so the key
// lists stay within their bundle budget (scripts/check-bundle-budget.mjs).
const SrRecordView = lazy(() =>
  import("./SrRecordView").then((module) => ({ default: module.SrRecordView })),
);

/** The full SR of a key (detail sheet, issue result). */
export function SrRecordViewLazy(props: SrRecordViewProps): React.JSX.Element {
  return (
    <Suspense
      fallback={
        <span className="sr-record">
          {props.valuesOnly ? null : <SrStatusLine record={props.record} />}
          <span className="sr-help" role="status">
            SR 정보를 불러오는 중입니다.
          </span>
        </span>
      }
    >
      <SrRecordView {...props} />
    </Suspense>
  );
}
