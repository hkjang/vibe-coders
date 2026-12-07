import { srAppliedItems, srValueText } from "./sr-format";
import type { SrRecord } from "./sr-model";
import { useSrSafeText } from "./sr-safe-text";
import { AppliedList } from "./SrAppliedList";
import { SrStatusLine } from "./SrStatusBadge";
import "./sr.css";

export interface SrRecordViewProps {
  record: SrRecord;
  /** Leave out the number/status line when the caller already shows it. */
  valuesOnly?: boolean;
}

/**
 * The SR a key records: number, status, when it was checked, the ITSM's message, the values
 * read and what they applied. Loaded on demand (key detail, issue result, "받은 값 보기").
 */
export function SrRecordView({ record, valuesOnly = false }: SrRecordViewProps): React.JSX.Element {
  const safe = useSrSafeText();
  const applied = srAppliedItems(record.applied);
  return (
    <div className="sr-record">
      {valuesOnly ? null : <SrStatusLine record={record} />}
      {record.message ? (
        <p className="sr-itsm-message">
          <span>ITSM 메시지</span> {safe(record.message)}
        </p>
      ) : null}
      {record.fields.length > 0 ? (
        <>
          <p className="sr-subtitle">ITSM 반환 값</p>
          <dl className="sr-values" aria-label="ITSM 반환 값">
            {record.fields.map((field, index) => (
              <div key={`${field.key}:${index}`}>
                <dt>{field.label || field.key}</dt>
                <dd>{safe(srValueText(field.value))}</dd>
              </div>
            ))}
          </dl>
        </>
      ) : null}
      {applied.length > 0 ? (
        <>
          <p className="sr-subtitle">SR로 적용된 값</p>
          <AppliedList items={applied} label="SR로 적용된 값" />
        </>
      ) : null}
    </div>
  );
}
