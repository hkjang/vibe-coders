import { FormField } from "@/shared/components/form/FormField";
import { Checkbox } from "@/shared/components/ui/Checkbox";
import { Input } from "@/shared/components/ui/Input";
import { SegmentedControl } from "@/shared/components/ui/SegmentedControl";
import { Textarea } from "@/shared/components/ui/Textarea";
import { formatNumber } from "@/shared/utils/format";

import {
  rateModeLabels,
  sectionLabels,
  type LimitDraft,
  type LimitErrors,
  type LimitScope,
  type LimitSection,
  type RateDraft,
  type RateMode,
} from "./limits-model";

interface LimitFormProps {
  idPrefix: string;
  scope: LimitScope;
  draft: LimitDraft;
  errors: LimitErrors;
  disabled: boolean;
  onChange: (draft: LimitDraft) => void;
  /** What "기본값 따름" resolves to, shown next to the choice. */
  inherited: { rpm: string; tpm: string };
  /** Bulk mode: only the checked sections are changed, and each has a checkbox. */
  sections?: ReadonlySet<LimitSection>;
  onToggleSection?: (section: LimitSection, on: boolean) => void;
  /** A team admin may only tighten: "제한 없음" is not offered (unless it is the current value). */
  tightenOnly?: boolean;
}

const rateModes: readonly RateMode[] = ["inherit", "unlimited", "value"];

/** The editable limits of one user or key, or of a bulk change. */
export function LimitForm({
  disabled,
  draft,
  errors,
  idPrefix,
  inherited,
  onChange,
  onToggleSection,
  scope,
  sections,
  tightenOnly = false,
}: LimitFormProps): React.JSX.Element {
  const bulk = sections !== undefined;
  const on = (section: LimitSection): boolean => !bulk || sections.has(section);
  const set = (patch: Partial<LimitDraft>): void => onChange({ ...draft, ...patch });
  const toggle = (section: LimitSection): React.JSX.Element | null =>
    bulk && onToggleSection ? (
      <Checkbox
        label={`${sectionLabels[section]} 바꾸기`}
        checked={sections.has(section)}
        disabled={disabled}
        onChange={(event) => onToggleSection(section, event.target.checked)}
      />
    ) : null;

  const quota = (period: "daily" | "monthly"): React.JSX.Element => {
    const tokensField = period === "daily" ? "dailyTokens" : "monthlyTokens";
    const krwField = period === "daily" ? "dailyKrw" : "monthlyKrw";
    const active = on(period);
    return (
      <div className="limits-block">
        {toggle(period)}
        <fieldset className="limits-fieldset" disabled={disabled || !active}>
          <legend>{sectionLabels[period]}</legend>
          <div className="limits-field-pair">
            <FormField
              label="금액 (원)"
              id={`${idPrefix}-${krwField}`}
              error={active ? errors[krwField] : undefined}
            >
              {(control) => (
                <Input
                  {...control}
                  inputMode="decimal"
                  placeholder="없음"
                  value={draft[krwField]}
                  onChange={(event) => set({ [krwField]: event.target.value })}
                />
              )}
            </FormField>
            <FormField
              label="토큰"
              id={`${idPrefix}-${tokensField}`}
              error={active ? errors[tokensField] : undefined}
            >
              {(control) => (
                <Input
                  {...control}
                  inputMode="numeric"
                  placeholder="없음"
                  value={draft[tokensField]}
                  onChange={(event) => set({ [tokensField]: event.target.value })}
                />
              )}
            </FormField>
          </div>
        </fieldset>
      </div>
    );
  };

  const rate = (dimension: "rpm" | "tpm"): React.JSX.Element => {
    const value: RateDraft = draft[dimension];
    const active = on(dimension);
    const label = dimension === "rpm" ? "RPM (분당 요청)" : "TPM (분당 토큰)";
    return (
      <div className="limits-block">
        {toggle(dimension)}
        <fieldset className="limits-fieldset" disabled={disabled || !active}>
          <legend>{label}</legend>
          <SegmentedControl
            label={`${dimension.toUpperCase()} 설정 방식`}
            value={value.mode}
            options={rateModes
              .filter((mode) => !tightenOnly || mode !== "unlimited" || value.mode === "unlimited")
              .map((mode) => ({
                value: mode,
                label:
                  mode === "inherit"
                    ? `${rateModeLabels.inherit} (${inherited[dimension]})`
                    : rateModeLabels[mode],
              }))}
            onChange={(mode) => set({ [dimension]: { ...value, mode } })}
          />
          {value.mode === "value" ? (
            <FormField
              label={`${dimension.toUpperCase()} 값`}
              id={`${idPrefix}-${dimension}`}
              error={active ? errors[dimension] : undefined}
            >
              {(control) => (
                <Input
                  {...control}
                  inputMode="numeric"
                  value={value.value}
                  onChange={(event) => set({ [dimension]: { ...value, value: event.target.value } })}
                />
              )}
            </FormField>
          ) : active && errors[dimension] ? (
            <p className="field-error" role="alert">
              {errors[dimension]}
            </p>
          ) : null}
        </fieldset>
      </div>
    );
  };

  return (
    <div className="limits-form">
      <section className="limits-form-group" aria-label="지출 한도">
        <h3>지출 한도</h3>
        <p className="limits-help">
          {scope === "user"
            ? "이 사용자의 모든 키 사용량을 합쳐 셉니다. 비워 두면 그 기간의 한도를 없앱니다."
            : "이 키의 사용량만 셉니다. 비워 두면 그 기간의 한도를 없앱니다."}{" "}
          기간은 서울 시간 기준입니다.
        </p>
        <div className="limits-form-grid">
          {quota("monthly")}
          {quota("daily")}
        </div>
      </section>
      <section className="limits-form-group" aria-label="속도 제한">
        <h3>속도 제한</h3>
        <p className="limits-help">
          {scope === "user"
            ? "사용자 값은 키 설정이 없는 키마다 적용되고, 이 사용자의 모든 키를 합친 양의 상한도 됩니다."
            : "키 값이 사용자 값과 기본값보다 우선합니다."}{" "}
          제한 없음은 기본값이 있어도 제한하지 않습니다.
        </p>
        <div className="limits-form-grid">
          {rate("rpm")}
          {rate("tpm")}
        </div>
        <FormField
          label="메모"
          id={`${idPrefix}-note`}
          description={`왜 바꿨는지 남겨 두면 감사 로그와 함께 보입니다. ${formatNumber(draft.note.length)} / 500자`}
          error={errors.note}
        >
          {(control) => (
            <Textarea
              {...control}
              rows={2}
              value={draft.note}
              disabled={disabled || !(on("rpm") || on("tpm"))}
              onChange={(event) => set({ note: event.target.value })}
            />
          )}
        </FormField>
      </section>
      {scope === "api_key" ? (
        <section className="limits-form-group" aria-label="요청당 상한">
          <h3>요청당 상한</h3>
          {toggle("budget")}
          <fieldset className="limits-fieldset" disabled={disabled || !on("budget")}>
            <legend className="sr-only">요청당 상한</legend>
            <FormField
              label="요청 1건의 예상 비용 상한 (원)"
              id={`${idPrefix}-budget`}
              description="예상 비용이 이 값을 넘는 요청은 보내기 전에 거절됩니다. 비워 두면 상한이 없습니다."
              error={on("budget") ? errors.budget : undefined}
            >
              {(control) => (
                <Input
                  {...control}
                  inputMode="decimal"
                  placeholder="없음"
                  value={draft.budget}
                  onChange={(event) => set({ budget: event.target.value })}
                />
              )}
            </FormField>
          </fieldset>
        </section>
      ) : null}
    </div>
  );
}
