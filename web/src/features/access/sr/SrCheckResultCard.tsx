import type { SrCheckResult } from "@/shared/api/domains/itsm-sr.schemas";
import { Badge } from "@/shared/components/ui/Badge";
import { InlineNotice, type NoticeTone } from "@/shared/components/ui/InlineNotice";

import { srAppliedItems, srOutcomeInfo, srValueText } from "./sr-format";
import { srStatusInfo } from "./sr-model";
import { useSrSafeText } from "./sr-safe-text";
import { AppliedList } from "./SrAppliedList";
import "./sr.css";

/** What a check found: approval, the ITSM's message, each return field and what the key gets. */
export function SrCheckResultCard({ result }: { result: SrCheckResult }): React.JSX.Element {
  const safe = useSrSafeText();
  const outcome = srOutcomeInfo(result.outcome);
  const applied = srAppliedItems(result.applied);
  // Not issuable is always the alarm; an issuable result keeps the outcome's own colour.
  const tone: NoticeTone = !result.issuable
    ? "danger"
    : outcome.tone === "success"
      ? "success"
      : outcome.tone === "info" || outcome.tone === "muted"
        ? "info"
        : "warning";
  return (
    <InlineNotice tone={tone} title={`SR 확인 결과: ${outcome.label}`} className="sr-result">
      <p className="sr-result-line">
        <span className="mono">{safe(result.sr_number)}</span>{" "}
        <Badge tone={outcome.tone}>{outcome.label}</Badge>{" "}
        {result.issuable ? (
          <strong>이 SR로 키를 발급할 수 있습니다.</strong>
        ) : (
          <strong>이 SR로는 키를 발급할 수 없습니다.</strong>
        )}
      </p>
      <p className="sr-help">{outcome.description}</p>
      {result.outcome === "unavailable" && result.issuable ? (
        <p className="sr-help">
          관리자 설정에 따라 확인 없이 발급되며, 키에는 &lsquo;{srStatusInfo("check_unavailable").label}
          &rsquo;로 기록됩니다.
        </p>
      ) : result.issuable && result.status ? (
        <p className="sr-help">
          발급하면 키에 &lsquo;{srStatusInfo(result.status).label}&rsquo;로 기록됩니다.
        </p>
      ) : null}
      {result.message ? (
        <p className="sr-itsm-message">
          <span>ITSM 메시지</span> {safe(result.message)}
        </p>
      ) : null}
      {result.fields.length > 0 ? (
        <dl className="sr-values" aria-label="ITSM 반환 값">
          {result.fields.map((field, index) => (
            <div key={`${field.key}:${index}`} data-invalid={field.error ? "true" : undefined}>
              <dt>{field.label || field.key}</dt>
              <dd>
                {safe(srValueText(field.value))}
                {field.error ? <span className="sr-field-error"> — {safe(field.error)}</span> : null}
              </dd>
            </div>
          ))}
        </dl>
      ) : null}
      {applied.length > 0 ? (
        <>
          <p className="sr-subtitle">발급하면 키에 적용될 값</p>
          <AppliedList items={applied} label="키에 적용될 값" />
          <p className="sr-help">
            SR 값은 키를 좁히기만 합니다. 더 작은 한도, 겹치는 권한·모델, 더 이른 만료가 적용됩니다.
          </p>
        </>
      ) : null}
    </InlineNotice>
  );
}
