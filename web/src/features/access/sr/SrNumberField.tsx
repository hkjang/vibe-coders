import type { UseFormRegisterReturn } from "react-hook-form";

import type { SrCheckResult, SrPolicy } from "@/shared/api/domains/itsm-sr.schemas";
import { FormField } from "@/shared/components/form/FormField";
import { Button } from "@/shared/components/ui/Button";
import { Input } from "@/shared/components/ui/Input";

import { srFieldDescription } from "./sr-format";
import { srDefaultLabel } from "./sr-rules";
import { SrCheckResultCard } from "./SrCheckResultCard";
import "./sr.css";

export interface SrCheckView {
  pending: boolean;
  result?: SrCheckResult;
  error?: string;
}

/**
 * The SR number input of a key issue form, with the administrator's label, placeholder and
 * help, a required marker when this issue route needs an SR, and the "SR 확인" pre-check.
 */
export function SrNumberField({
  policy,
  required,
  registration,
  error,
  check,
  checkDisabled,
  onCheck,
}: {
  policy: SrPolicy;
  required: boolean;
  registration: UseFormRegisterReturn;
  error?: string;
  check: SrCheckView;
  checkDisabled: boolean;
  onCheck: () => void;
}): React.JSX.Element {
  return (
    <div className="sr-field">
      <FormField
        label={policy.label || srDefaultLabel}
        required={required}
        error={error}
        description={srFieldDescription(policy, required)}
      >
        {(control) => (
          <div className="sr-input-row">
            <Input
              {...control}
              {...registration}
              placeholder={policy.placeholder || undefined}
              autoComplete="off"
              spellCheck={false}
            />
            <Button type="button" disabled={checkDisabled || check.pending} onClick={onCheck}>
              {check.pending ? "확인 중" : "SR 확인"}
            </Button>
          </div>
        )}
      </FormField>
      {check.error ? (
        <p className="form-error" role="alert">
          {check.error}
        </p>
      ) : null}
      {check.result ? <SrCheckResultCard result={check.result} /> : null}
    </div>
  );
}
