import { useState, type RefObject } from "react";

import { feedbackCategoryLabel, feedbackStatusOf } from "@/features/console/feedback/support-model";
import {
  feedbackStatuses,
  supportLimits,
  type AdminFeedback,
  type FeedbackStatus,
  type FeedbackUpdate,
} from "@/shared/api/domains/console-support";
import { FormField } from "@/shared/components/form/FormField";
import { Badge } from "@/shared/components/ui/Badge";
import { Button } from "@/shared/components/ui/Button";
import { InlineNotice } from "@/shared/components/ui/InlineNotice";
import { KeyValueList } from "@/shared/components/ui/KeyValueList";
import { Select } from "@/shared/components/ui/Select";
import { Sheet } from "@/shared/components/ui/Sheet";
import { Textarea } from "@/shared/components/ui/Textarea";
import { useDraftGuard } from "@/shared/unsaved/use-draft-guard";
import { formatDateTime } from "@/shared/utils/format";

import { adminStatusLabels, kindLabels, ko } from "./support-admin-labels";

interface FeedbackDetailSheetProps {
  row: AdminFeedback;
  canWrite: boolean;
  writeReason: string | undefined;
  returnFocusRef: RefObject<HTMLElement | null>;
  onClose: () => void;
  onSave: (body: FeedbackUpdate) => Promise<unknown>;
}

/** Mount per item (with a key): the reply draft starts from the stored reply. */
export function FeedbackDetailSheet({
  canWrite,
  onClose,
  onSave,
  returnFocusRef,
  row,
  writeReason,
}: FeedbackDetailSheetProps): React.JSX.Element {
  const stored = feedbackStatusOf(row.status);
  const [reply, setReply] = useState(row.reply);
  const [chosenStatus, setChosenStatus] = useState<FeedbackStatus | undefined>();
  const replyChanged = reply.trim() !== row.reply.trim();
  // Writing a reply to something still waiting is, unless told otherwise, answering it.
  const status =
    chosenStatus ??
    (replyChanged && reply.trim() !== "" && (stored === "open" || stored === "in_progress")
      ? "answered"
      : stored);
  const statusChanged = status !== stored;
  const tooLong = reply.trim().length > supportLimits.feedbackReply;
  const dirty = replyChanged || statusChanged;
  const guard = useDraftGuard({ dirty, onDiscard: onClose });

  const save = (): void => {
    if (!canWrite || !dirty || tooLong) return;
    const body: FeedbackUpdate = {
      ...(statusChanged ? { status } : {}),
      ...(replyChanged ? { reply: reply.trim() } : {}),
    };
    // The mutation hook shows the failure; the sheet stays open with the draft.
    void guard.run(
      () => onSave(body),
      () => undefined,
    );
  };

  return (
    <Sheet
      open
      size="wide"
      returnFocusRef={returnFocusRef}
      title={row.subject || `${kindLabels[row.kind] ?? row.kind} 상세`}
      description="작성자가 보낸 내용과 답변입니다. 내용의 민감한 값은 저장 전에 가려졌습니다."
      onOpenChange={(open) => {
        if (!open) guard.requestClose();
      }}
      footer={
        <>
          <Button onClick={() => guard.requestClose()} disabled={guard.pending}>
            닫기
          </Button>
          <Button variant="primary" disabled={!canWrite || !dirty || tooLong || guard.pending} onClick={save}>
            {guard.pending ? "저장 중" : "답변·상태 저장"}
          </Button>
        </>
      }
    >
      <div className="support-admin-detail">
        <KeyValueList
          columns={2}
          items={[
            { label: "작성자", value: row.user_email || row.user_id, mono: true },
            { label: "접수 시각", value: formatDateTime(row.created_at) },
            { label: "종류", value: kindLabels[row.kind] ?? row.kind },
            { label: "분류", value: feedbackCategoryLabel(row.category, ko) },
            { label: "보던 화면", value: row.page, mono: true },
            { label: "만족도", value: row.rating > 0 ? `${String(row.rating)} / 5` : "" },
            {
              label: "현재 상태",
              value: <Badge tone={adminStatusLabels[stored].tone}>{adminStatusLabels[stored].label}</Badge>,
            },
            { label: "답변 시각", value: row.replied_at ? formatDateTime(row.replied_at) : "" },
          ]}
        />

        <section aria-label="보낸 내용">
          <h3>보낸 내용</h3>
          <p className="support-admin-message">{row.message}</p>
        </section>

        {canWrite ? null : (
          <InlineNotice tone="warning">
            {writeReason ?? "변경 권한이 없어 읽기만 할 수 있습니다."}
          </InlineNotice>
        )}

        <FormField
          label="답변"
          description={`작성자가 내역에서 봅니다. ${String(reply.trim().length)} / ${String(supportLimits.feedbackReply)}자`}
          error={tooLong ? `답변은 ${String(supportLimits.feedbackReply)}자까지입니다.` : undefined}
        >
          {(control) => (
            <Textarea
              {...control}
              rows={7}
              value={reply}
              disabled={!canWrite || guard.pending}
              onChange={(event) => setReply(event.target.value)}
            />
          )}
        </FormField>
        <FormField
          label="상태"
          description={
            chosenStatus === undefined && statusChanged
              ? "답변을 쓰면 '답변 완료'로 바뀝니다. 다른 상태로 두려면 직접 고르세요."
              : undefined
          }
        >
          {(control) => (
            <Select
              {...control}
              value={status}
              disabled={!canWrite || guard.pending}
              onChange={(event) => setChosenStatus(feedbackStatusOf(event.target.value))}
            >
              {feedbackStatuses.map((value) => (
                <option key={value} value={value}>
                  {adminStatusLabels[value].label}
                </option>
              ))}
            </Select>
          )}
        </FormField>
      </div>
    </Sheet>
  );
}
