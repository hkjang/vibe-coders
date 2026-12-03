import { useState, type RefObject } from "react";

import type { LimitBulkResult } from "@/shared/api/domains/limits-admin";
import { limitBounds } from "@/shared/api/domains/limits-admin";
import { Badge } from "@/shared/components/ui/Badge";
import { Button } from "@/shared/components/ui/Button";
import { Dialog } from "@/shared/components/ui/Dialog";
import { InlineNotice } from "@/shared/components/ui/InlineNotice";
import { useDraftGuard } from "@/shared/unsaved/use-draft-guard";
import { formatNumber } from "@/shared/utils/format";

import { LimitForm } from "./LimitForm";
import {
  bodyForSections,
  describeOwn,
  emptyDraft,
  sectionLabels,
  validateDraft,
  type LimitDraft,
  type LimitScope,
  type LimitSection,
} from "./limits-model";
import { teamAdminTightenNotice, type LimitWrites } from "./use-limits-admin";

interface LimitBulkDialogProps {
  scope: LimitScope;
  /** Selected ids with their labels. */
  targets: ReadonlyMap<string, string>;
  writes: LimitWrites;
  returnFocusRef: RefObject<HTMLElement | null>;
  onClose: () => void;
  onApplied: () => void;
}

const sectionOrder: readonly LimitSection[] = ["monthly", "daily", "rpm", "tpm", "budget"];

/**
 * One change applied to many users or keys. Nothing is written until the preview
 * has been seen: the server computes every target's before and after in a
 * transaction it rolls back, and the same request then applies it.
 */
export function LimitBulkDialog({
  onApplied,
  onClose,
  returnFocusRef,
  scope,
  targets,
  writes,
}: LimitBulkDialogProps): React.JSX.Element {
  const [draft, setDraft] = useState<LimitDraft>(emptyDraft);
  const [sections, setSections] = useState<ReadonlySet<LimitSection>>(new Set());
  const [preview, setPreview] = useState<{ key: string; result: LimitBulkResult } | null>(null);
  const [showErrors, setShowErrors] = useState(false);
  const ids = [...targets.keys()];
  const errors = validateDraft(draft, scope, sections);
  const invalid = Object.keys(errors).length > 0;
  const body = { scope, ids, change: bodyForSections(draft, scope, sections), dry_run: true };
  const requestKey = JSON.stringify(body);
  // A preview stands for exactly the change it was made for; any edit retires it.
  const currentPreview = preview?.key === requestKey ? preview.result : null;
  const tooMany = ids.length > limitBounds.bulk;
  const dirty = sections.size > 0;
  const guard = useDraftGuard({
    dirty,
    externalPending: writes.previewBulk.isPending,
    onDiscard: onClose,
  });

  const runPreview = (): void => {
    if (invalid) {
      setShowErrors(true);
      return;
    }
    writes.previewBulk.mutate(body, { onSuccess: (result) => setPreview({ key: requestKey, result }) });
  };
  const apply = (): void => {
    if (!currentPreview) return;
    void guard.run(
      () => writes.applyBulk.mutateAsync({ ...body, dry_run: false }),
      () => undefined,
      () => onApplied(),
    );
  };

  return (
    <Dialog
      open
      wide
      scrollBody
      scrollBodyLabel="일괄 변경 내용"
      returnFocusRef={returnFocusRef}
      title={`${formatNumber(ids.length)}개 ${scope === "user" ? "사용자" : "키"} 한도 일괄 변경`}
      description="바꿀 항목만 골라 값을 넣고 미리보기로 대상마다 무엇이 바뀌는지 확인한 뒤 적용합니다. 고르지 않은 항목은 그대로 둡니다."
      onOpenChange={(open) => {
        if (!open) guard.requestClose();
      }}
      footer={
        <>
          <Button onClick={() => guard.requestClose()} disabled={guard.pending}>
            취소
          </Button>
          <Button
            disabled={sections.size === 0 || tooMany || writes.previewBulk.isPending || guard.pending}
            onClick={runPreview}
          >
            {writes.previewBulk.isPending ? "미리보는 중" : "미리보기"}
          </Button>
          <Button
            variant="primary"
            disabled={
              !currentPreview || currentPreview.changed === 0 || currentPreview.refused > 0 || guard.pending
            }
            onClick={apply}
          >
            {guard.pending
              ? "적용 중"
              : currentPreview
                ? `${formatNumber(currentPreview.changed)}개에 적용`
                : "적용"}
          </Button>
        </>
      }
    >
      <div className="limits-bulk">
        {tooMany ? (
          <InlineNotice tone="danger">
            한 번에 {formatNumber(limitBounds.bulk)}개까지 바꿀 수 있습니다. 선택을 줄이세요.
          </InlineNotice>
        ) : null}
        <p className="limits-muted">
          대상:{" "}
          {ids
            .slice(0, 5)
            .map((id) => targets.get(id) || id)
            .join(", ")}
          {ids.length > 5 ? ` 외 ${formatNumber(ids.length - 5)}개` : ""}
        </p>
        {writes.teamAdmin ? (
          <InlineNotice tone="info">
            {teamAdminTightenNotice}. 미리보기가 대상마다 바꿀 수 없는 이유를 알려 주고, 그런 대상이 있으면
            적용할 수 없습니다.
          </InlineNotice>
        ) : null}
        <LimitForm
          idPrefix="limit-bulk"
          scope={scope}
          draft={draft}
          errors={showErrors ? errors : {}}
          disabled={!writes.targetAccess.allowed || guard.pending}
          inherited={{ rpm: "대상별", tpm: "대상별" }}
          tightenOnly={writes.teamAdmin}
          sections={sections}
          onToggleSection={(section, on) => {
            const next = new Set(sections);
            if (on) next.add(section);
            else next.delete(section);
            setSections(next);
          }}
          onChange={setDraft}
        />
        {preview && !currentPreview ? (
          <InlineNotice tone="info">내용이 바뀌었습니다. 적용하기 전에 다시 미리보기 하세요.</InlineNotice>
        ) : null}
        {currentPreview ? (
          <section className="limits-preview" aria-label="미리보기">
            <h3>미리보기</h3>
            <p>
              {formatNumber(currentPreview.affected)}개 중 {formatNumber(currentPreview.changed)}개가
              바뀝니다.
              {currentPreview.changed < currentPreview.affected - currentPreview.refused
                ? ` ${formatNumber(currentPreview.affected - currentPreview.refused - currentPreview.changed)}개는 이미 같은 값입니다.`
                : ""}
            </p>
            {currentPreview.refused > 0 ? (
              <InlineNotice tone="danger" title="적용할 수 없습니다.">
                {formatNumber(currentPreview.refused)}개 대상은 한도를 낮추는 변경이 아니어서 바꿀 수
                없습니다. 아래 표에서 이유를 확인하고 값을 고치거나 그 대상을 빼세요.
              </InlineNotice>
            ) : null}
            <div className="data-table-shell">
              <div className="data-table-scroll">
                <table className="data-table limits-preview-table" aria-label="대상별 변경 전후">
                  <thead>
                    <tr>
                      <th scope="col">대상</th>
                      {sectionOrder
                        .filter((section) => sections.has(section))
                        .map((section) => (
                          <th key={section} scope="col">
                            {sectionLabels[section]}
                          </th>
                        ))}
                    </tr>
                  </thead>
                  <tbody>
                    {currentPreview.targets.map((target) => {
                      const before = describeOwn(target.before, scope);
                      const after = describeOwn(target.after, scope);
                      return (
                        <tr key={target.id}>
                          <td>
                            {target.label || target.id}{" "}
                            {target.refusal ? (
                              <>
                                <Badge tone="danger">바꿀 수 없음</Badge>
                                <span className="limits-refusal">{target.refusal.message}</span>
                              </>
                            ) : target.changed ? null : (
                              <Badge tone="muted">변경 없음</Badge>
                            )}
                          </td>
                          {sectionOrder
                            .filter((section) => sections.has(section))
                            .map((section) => (
                              <td key={section}>
                                {before[section] === after[section] ? (
                                  <span className="limits-muted">{after[section]}</span>
                                ) : (
                                  <span className="limits-diff">
                                    <del>{before[section]}</del> → <ins>{after[section]}</ins>
                                  </span>
                                )}
                              </td>
                            ))}
                        </tr>
                      );
                    })}
                  </tbody>
                </table>
              </div>
            </div>
          </section>
        ) : null}
      </div>
    </Dialog>
  );
}
