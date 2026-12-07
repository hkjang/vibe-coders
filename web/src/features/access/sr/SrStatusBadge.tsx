import { Badge } from "@/shared/components/ui/Badge";
import { formatDateTime } from "@/shared/utils/format";

import { srStatusInfo, type SrRecord } from "./sr-model";
import { useSrSafeText } from "./sr-safe-text";
import "./sr-line.css";

export function SrStatusBadge({ status }: { status: string }): React.JSX.Element {
  const info = srStatusInfo(status);
  return <Badge tone={info.tone}>{info.label}</Badge>;
}

/** One line for a key's SR: number, status and when it was checked. */
export function SrStatusLine({ record }: { record: SrRecord }): React.JSX.Element {
  const safe = useSrSafeText();
  return (
    <span className="sr-result-line">
      {record.number ? <span className="mono">{safe(record.number)}</span> : null}{" "}
      <SrStatusBadge status={record.status} />
      {record.checkedAt ? <span className="sr-help"> · 확인 {formatDateTime(record.checkedAt)}</span> : null}
    </span>
  );
}
