import { useState } from "react";

import type { SrRecord } from "./sr-model";
import { SrRecordViewLazy } from "./SrRecordViewLazy";
import { srHasDetails } from "./sr-rules";
import { SrStatusLine } from "./SrStatusBadge";

/** A list line: the SR's number and status, with its values behind a disclosure. */
export function SrRecordLine({ record }: { record: SrRecord }): React.JSX.Element {
  const [open, setOpen] = useState(false);
  return (
    <span className="sr-record">
      <SrStatusLine record={record} />
      {srHasDetails(record) ? (
        <details className="sr-details" onToggle={(event) => setOpen(event.currentTarget.open)}>
          <summary>SR에서 받은 값 보기</summary>
          {open ? <SrRecordViewLazy record={record} valuesOnly /> : null}
        </details>
      ) : null}
    </span>
  );
}
