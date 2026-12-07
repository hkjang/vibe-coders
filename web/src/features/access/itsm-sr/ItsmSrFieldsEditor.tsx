import { ArrowDown, ArrowUp, Plus, Trash2 } from "lucide-react";
import { Fragment, useState } from "react";

import { srApplyTargets, srFieldTypes } from "@/shared/api/domains/itsm-sr.schemas";
import { Button } from "@/shared/components/ui/Button";
import { Input } from "@/shared/components/ui/Input";
import { SectionCard } from "@/shared/components/ui/SectionCard";
import { Select } from "@/shared/components/ui/Select";

import {
  applyAccepts,
  emptyField,
  isApplyTarget,
  isFieldType,
  maxSrFields,
  srApplyHelp,
  srApplyLabels,
  srFieldTypeLabels,
  valueMapTypes,
  type DraftErrors,
  type FieldDraft,
  type ValueMapRow,
} from "./itsm-sr-model";

function CellError({ id, message }: { id: string; message?: string }) {
  return message ? (
    <span className="field-error itsm-sr-cell-error" id={id} role="alert">
      {message}
    </span>
  ) : null;
}

function ValueMapEditor({
  field,
  name,
  error,
  onChange,
}: {
  field: FieldDraft;
  name: string;
  error?: string;
  onChange: (rows: ValueMapRow[]) => void;
}): React.JSX.Element {
  const rows = field.valueMap;
  return (
    <div className="itsm-sr-value-map" role="group" aria-label={`${name} 값 매핑`}>
      <p className="itsm-sr-help">
        ITSM이 보내는 값을 게이트웨이 값으로 바꿉니다. 목록이면 항목마다 바꾸고, 매핑에 없는 값은 그대로
        씁니다. 예: chat → chat:completion
      </p>
      {rows.length === 0 ? <p className="itsm-sr-help">매핑이 없습니다.</p> : null}
      {rows.map((row, index) => (
        <div className="itsm-sr-value-map-row" key={index}>
          <Input
            aria-label={`${name} 값 매핑 ${index + 1}번 ITSM 값`}
            placeholder="ITSM 값"
            value={row.from}
            onChange={(event) =>
              onChange(
                rows.map((item, itemIndex) =>
                  itemIndex === index ? { ...item, from: event.target.value } : item,
                ),
              )
            }
          />
          <span aria-hidden="true">→</span>
          <Input
            aria-label={`${name} 값 매핑 ${index + 1}번 게이트웨이 값`}
            placeholder="게이트웨이 값"
            value={row.to}
            onChange={(event) =>
              onChange(
                rows.map((item, itemIndex) =>
                  itemIndex === index ? { ...item, to: event.target.value } : item,
                ),
              )
            }
          />
          <Button
            size="small"
            variant="ghost"
            aria-label={`${name} 값 매핑 ${index + 1}번 삭제`}
            onClick={() => onChange(rows.filter((_, itemIndex) => itemIndex !== index))}
          >
            <Trash2 aria-hidden="true" />
          </Button>
        </div>
      ))}
      <div>
        <Button size="small" onClick={() => onChange([...rows, { from: "", to: "" }])}>
          <Plus aria-hidden="true" /> 매핑 추가
        </Button>
      </div>
      {error ? (
        <p className="field-error" role="alert">
          {error}
        </p>
      ) : null}
    </div>
  );
}

/**
 * The values read from the ITSM answer: recorded on the key, and applied to one of its
 * limits or permissions when a target is chosen. A target accepts only its field type.
 */
export function ItsmSrFieldsEditor({
  fields,
  errors,
  onChange,
}: {
  fields: FieldDraft[];
  errors: DraftErrors;
  onChange: (fields: FieldDraft[]) => void;
}): React.JSX.Element {
  const [openMaps, setOpenMaps] = useState<ReadonlySet<number>>(new Set());
  const patch = (index: number, change: Partial<FieldDraft>): void =>
    onChange(fields.map((field, itemIndex) => (itemIndex === index ? { ...field, ...change } : field)));
  const move = (index: number, offset: number): void => {
    const target = index + offset;
    if (target < 0 || target >= fields.length) return;
    const next = [...fields];
    const [item] = next.splice(index, 1);
    if (item) next.splice(target, 0, item);
    onChange(next);
  };
  const toggleMap = (id: number): void =>
    setOpenMaps((previous) => {
      const next = new Set(previous);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  const usedTargets = (index: number): Set<string> =>
    new Set(
      fields
        .filter((field, itemIndex) => itemIndex !== index && field.apply !== "none")
        .map((field) => field.apply),
    );

  return (
    <SectionCard
      title="반환 필드"
      description="ITSM 응답에서 읽을 값입니다(활용 목적, 호출 한도, 토큰 한도, 활용 API 종류 등). 모든 값은 키에 기록되고, 적용 대상을 고르면 키의 한도·권한에 반영합니다. 적용은 키를 좁히기만 합니다(더 작은 한도, 겹치는 권한, 더 이른 만료)."
      actions={
        <Button
          size="small"
          className="itsm-sr-nowrap"
          disabled={fields.length >= maxSrFields}
          onClick={() => onChange([...fields, emptyField()])}
        >
          <Plus aria-hidden="true" /> 필드 추가
        </Button>
      }
    >
      <div
        className="data-table-scroll itsm-sr-fields"
        role="region"
        aria-label="반환 필드 목록"
        tabIndex={0}
        onFocus={(event) => {
          if (event.target !== event.currentTarget)
            event.target.scrollIntoView({ block: "nearest", inline: "nearest" });
        }}
      >
        <table className="data-table">
          <caption className="sr-only">반환 필드</caption>
          <thead>
            <tr>
              <th scope="col">키</th>
              <th scope="col">이름</th>
              <th scope="col">응답 경로</th>
              <th scope="col">형식</th>
              <th scope="col">필수</th>
              <th scope="col">적용 대상</th>
              <th scope="col">작업</th>
            </tr>
          </thead>
          <tbody>
            {fields.length === 0 ? (
              <tr>
                <td colSpan={7} className="itsm-sr-empty">
                  반환 필드가 없습니다. 승인 여부만 확인하고 다른 값은 읽지 않습니다.
                </td>
              </tr>
            ) : (
              fields.map((field, index) => {
                const name = `${index + 1}번 필드`;
                const at = (key: string) => `fields.${index}.${key}`;
                const errorId = (key: string) => `itsm-sr-field-${field.id}-${key}-error`;
                const described = (key: string) => (errors[at(key)] ? errorId(key) : undefined);
                const used = usedTargets(index);
                const applyOptions = srApplyTargets.filter((target) => applyAccepts(target, field.type));
                const mapAllowed = valueMapTypes.some((type) => type === field.type);
                const mapOpen = openMaps.has(field.id) || Boolean(errors[at("valueMap")]);
                return (
                  <Fragment key={field.id}>
                    <tr>
                      <td>
                        <Input
                          aria-label={`${name} 키`}
                          aria-invalid={errors[at("key")] ? true : undefined}
                          aria-describedby={described("key")}
                          className="mono"
                          placeholder="purpose"
                          spellCheck={false}
                          value={field.key}
                          onChange={(event) => patch(index, { key: event.target.value })}
                        />
                        <CellError id={errorId("key")} message={errors[at("key")]} />
                      </td>
                      <td>
                        <Input
                          aria-label={`${name} 이름`}
                          aria-invalid={errors[at("label")] ? true : undefined}
                          aria-describedby={described("label")}
                          placeholder="활용 목적"
                          value={field.label}
                          onChange={(event) => patch(index, { label: event.target.value })}
                        />
                        <CellError id={errorId("label")} message={errors[at("label")]} />
                      </td>
                      <td>
                        <Input
                          aria-label={`${name} 응답 경로`}
                          aria-invalid={errors[at("path")] ? true : undefined}
                          aria-describedby={described("path")}
                          className="mono"
                          placeholder="data.purpose"
                          spellCheck={false}
                          value={field.path}
                          onChange={(event) => patch(index, { path: event.target.value })}
                        />
                        <CellError id={errorId("path")} message={errors[at("path")]} />
                      </td>
                      <td>
                        <Select
                          aria-label={`${name} 형식`}
                          aria-invalid={errors[at("type")] ? true : undefined}
                          value={field.type}
                          onChange={(event) => {
                            const type = event.target.value;
                            // A target that cannot read the new type falls back to recording only.
                            patch(index, {
                              type,
                              apply: applyAccepts(field.apply, type) ? field.apply : "none",
                            });
                          }}
                        >
                          {isFieldType(field.type) ? null : (
                            <option value={field.type}>{field.type} (알 수 없음)</option>
                          )}
                          {srFieldTypes.map((type) => (
                            <option key={type} value={type}>
                              {srFieldTypeLabels[type]}
                            </option>
                          ))}
                        </Select>
                        <CellError id={errorId("type")} message={errors[at("type")]} />
                      </td>
                      <td>
                        <input
                          type="checkbox"
                          aria-label={`${name} 필수`}
                          title="값이 없으면 발급을 거부합니다"
                          checked={field.required}
                          onChange={(event) => patch(index, { required: event.target.checked })}
                        />
                      </td>
                      <td>
                        <Select
                          aria-label={`${name} 적용 대상`}
                          aria-invalid={errors[at("apply")] ? true : undefined}
                          aria-describedby={described("apply")}
                          value={field.apply}
                          onChange={(event) => patch(index, { apply: event.target.value })}
                        >
                          {applyOptions.some((target) => target === field.apply) ? null : (
                            <option value={field.apply}>
                              {isApplyTarget(field.apply) ? srApplyLabels[field.apply] : field.apply} (형식과
                              맞지 않음)
                            </option>
                          )}
                          {applyOptions.map((target) => (
                            <option
                              key={target}
                              value={target}
                              disabled={target !== field.apply && used.has(target)}
                            >
                              {srApplyLabels[target]}
                              {target !== field.apply && used.has(target) ? " (다른 필드가 사용 중)" : ""}
                            </option>
                          ))}
                        </Select>
                        <CellError id={errorId("apply")} message={errors[at("apply")]} />
                        {isApplyTarget(field.apply) && srApplyHelp[field.apply] ? (
                          <span className="itsm-sr-help itsm-sr-cell-help">{srApplyHelp[field.apply]}</span>
                        ) : null}
                      </td>
                      <td>
                        <div className="table-actions itsm-sr-field-actions">
                          <Button
                            size="small"
                            aria-expanded={mapOpen}
                            disabled={!mapAllowed && field.valueMap.length === 0}
                            title={mapAllowed ? undefined : "값 매핑은 문자열·목록 형식에서만 씁니다"}
                            onClick={() => toggleMap(field.id)}
                          >
                            값 매핑{field.valueMap.length ? ` ${field.valueMap.length}` : ""}
                          </Button>
                          <Button
                            size="small"
                            variant="ghost"
                            aria-label={`${name} 위로`}
                            disabled={index === 0}
                            onClick={() => move(index, -1)}
                          >
                            <ArrowUp aria-hidden="true" />
                          </Button>
                          <Button
                            size="small"
                            variant="ghost"
                            aria-label={`${name} 아래로`}
                            disabled={index === fields.length - 1}
                            onClick={() => move(index, 1)}
                          >
                            <ArrowDown aria-hidden="true" />
                          </Button>
                          <Button
                            size="small"
                            variant="ghost"
                            aria-label={`${name} 삭제`}
                            onClick={() => onChange(fields.filter((_, itemIndex) => itemIndex !== index))}
                          >
                            <Trash2 aria-hidden="true" /> 삭제
                          </Button>
                        </div>
                      </td>
                    </tr>
                    {mapOpen ? (
                      <tr className="itsm-sr-value-map-cell">
                        <td colSpan={7}>
                          <ValueMapEditor
                            field={field}
                            name={name}
                            error={errors[at("valueMap")]}
                            onChange={(valueMap) => patch(index, { valueMap })}
                          />
                        </td>
                      </tr>
                    ) : null}
                  </Fragment>
                );
              })
            )}
          </tbody>
        </table>
      </div>
      {errors.fields ? (
        <p className="field-error" role="alert">
          {errors.fields}
        </p>
      ) : null}
      <p className="itsm-sr-help">
        {fields.length}/{maxSrFields}개. 숫자 형식 필드만 한도에, 목록 형식 필드만 권한 범위·허용 모델에,
        문자열 형식 필드만 만료일에 적용할 수 있습니다. 한 적용 대상은 한 필드만 씁니다.
      </p>
    </SectionCard>
  );
}
