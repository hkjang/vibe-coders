import { Pencil, Pin, Plus, Trash2 } from "lucide-react";
import { useRef, useState } from "react";

import { managedRoleLabel } from "@/config/ui-labels";
import { QueryNotice, UpdatedAt } from "@/features/access/access-ui";
import { noticeTone } from "@/features/console/notices/notice-model";
import type { AdminNotice } from "@/shared/api/domains/console-support";
import { LoadingState } from "@/shared/components/state/PageStates";
import { Badge } from "@/shared/components/ui/Badge";
import { Button } from "@/shared/components/ui/Button";
import { ConfirmDialog } from "@/shared/components/ui/ConfirmDialog";
import { EmptyState } from "@/shared/components/ui/EmptyState";
import { SectionCard } from "@/shared/components/ui/SectionCard";
import type { FeatureReadOwner } from "@/shared/hooks/use-feature-read-owner";

import { NoticeEditorDialog } from "./NoticeEditorDialog";
import { noticeLevelLabels, noticeState, noticeStateLabels, noticeWriteOf } from "./notice-form";
import { formatSeoul } from "./seoul-time";
import { useAdminNotices, type useSupportAdminWrites } from "./use-support-admin";

interface NoticesAdminTabProps {
  owner: FeatureReadOwner;
  writes: ReturnType<typeof useSupportAdminWrites>;
}

type Editing = { notice: AdminNotice | undefined; key: number };

export function NoticesAdminTab({ owner, writes }: NoticesAdminTabProps): React.JSX.Element {
  const notices = useAdminNotices(owner, true);
  const rows = notices.data?.rows ?? [];
  const [editing, setEditing] = useState<Editing | undefined>();
  const [deleting, setDeleting] = useState<AdminNotice | undefined>();
  // Fixed when the tab opens; the state column must not flicker while reading.
  const [now] = useState(() => Date.now());
  const createTrigger = useRef<HTMLButtonElement>(null);
  const rowTrigger = useRef<HTMLElement | null>(null);
  const editorKey = useRef(0);
  const canWrite = writes.noticeAccess.allowed;

  const openEditor = (notice: AdminNotice | undefined, trigger: HTMLElement | null): void => {
    rowTrigger.current = trigger;
    editorKey.current += 1;
    setEditing({ notice, key: editorKey.current });
  };

  return (
    <SectionCard
      title="공지"
      description="사용자 콘솔의 공지 화면에 보이는 글을 작성합니다. 게시 기간과 대상 역할에 맞는 사용자에게만 보입니다."
      actions={
        <Button
          ref={createTrigger}
          variant="primary"
          disabled={!canWrite}
          onClick={() => openEditor(undefined, null)}
        >
          <Plus aria-hidden="true" /> 공지 작성
        </Button>
      }
    >
      {notices.isError ? (
        <QueryNotice
          error={notices.error}
          hasData={Boolean(notices.data)}
          label="공지 목록"
          onRetry={() => void notices.refetch()}
        />
      ) : null}
      {notices.isPending ? (
        <LoadingState label="공지 목록을 불러오는 중입니다." />
      ) : notices.data && rows.length === 0 ? (
        <EmptyState
          title="등록한 공지가 없습니다."
          description="'공지 작성'으로 점검 일정이나 변경 사항을 사용자에게 알리세요."
        />
      ) : notices.data ? (
        <div className="data-table-shell">
          <div className="data-table-scroll">
            <table className="data-table support-admin-table" aria-label="공지 목록">
              <thead>
                <tr>
                  <th scope="col">제목</th>
                  <th scope="col">등급</th>
                  <th scope="col">상태</th>
                  <th scope="col">게시 기간 (한국 시간)</th>
                  <th scope="col">대상</th>
                  <th scope="col">
                    <span className="sr-only">작업</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {rows.map((row) => {
                  const state = noticeStateLabels[noticeState(row, now)];
                  return (
                    <tr key={row.id}>
                      <th scope="row" className="support-admin-title-cell">
                        {row.pinned ? (
                          <span className="support-admin-pin">
                            <Pin aria-hidden="true" />
                            <span className="sr-only">상단 고정</span>
                          </span>
                        ) : null}
                        {row.title}
                      </th>
                      <td>
                        <Badge tone={noticeTone(row.level)}>
                          {noticeLevelLabels[row.level as keyof typeof noticeLevelLabels] ?? row.level}
                        </Badge>
                      </td>
                      <td>
                        <Badge tone={state.tone}>{state.label}</Badge>
                      </td>
                      <td>
                        {formatSeoul(row.starts_at) || "즉시"} ~ {formatSeoul(row.ends_at) || "계속"}
                      </td>
                      <td>
                        {row.audience_roles.length === 0
                          ? "모든 사용자"
                          : row.audience_roles.map(managedRoleLabel).join(", ")}
                      </td>
                      <td>
                        <span className="table-actions">
                          <Button
                            size="small"
                            aria-label={`${row.title} 수정`}
                            onClick={(event) => openEditor(row, event.currentTarget)}
                          >
                            <Pencil aria-hidden="true" /> 수정
                          </Button>
                          <Button
                            size="small"
                            variant="danger"
                            disabled={!canWrite}
                            aria-label={`${row.title} 삭제`}
                            onClick={(event) => {
                              rowTrigger.current = event.currentTarget;
                              setDeleting(row);
                            }}
                          >
                            <Trash2 aria-hidden="true" /> 삭제
                          </Button>
                        </span>
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        </div>
      ) : null}
      <UpdatedAt at={notices.dataUpdatedAt} />

      {editing ? (
        <NoticeEditorDialog
          key={editing.key}
          notice={editing.notice}
          canWrite={canWrite}
          returnFocusRef={editing.notice ? rowTrigger : createTrigger}
          onClose={() => setEditing(undefined)}
          onSubmit={(values) =>
            writes.saveNotice.mutateAsync({ id: editing.notice?.id ?? "", body: noticeWriteOf(values) })
          }
        />
      ) : null}

      <ConfirmDialog
        open={deleting !== undefined}
        onOpenChange={(open) => {
          if (!open) setDeleting(undefined);
        }}
        returnFocusRef={rowTrigger}
        tone="danger"
        title="공지를 삭제할까요?"
        description={`'${deleting?.title ?? ""}' 공지가 모든 사용자 화면에서 사라지고 되돌릴 수 없습니다. 잠시 내리려면 삭제 대신 '게시 사용'을 끄세요.`}
        confirmLabel="삭제"
        confirmDisabled={!canWrite}
        onConfirm={() => (deleting ? writes.deleteNotice.mutateAsync(deleting.id) : undefined)}
      />
    </SectionCard>
  );
}
