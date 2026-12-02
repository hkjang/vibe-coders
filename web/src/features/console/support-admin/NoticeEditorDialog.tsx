import type { RefObject } from "react";

import { managedRoleLabel } from "@/config/ui-labels";
import { NoticeBand } from "@/features/console/notices/NoticeBand";
import { noticeLevels, supportLimits, type AdminNotice } from "@/shared/api/domains/console-support";
import { FormDialog } from "@/shared/components/form/FormDialog";
import { FormField } from "@/shared/components/form/FormField";
import { useZodForm } from "@/shared/components/form/use-zod-form";
import { Checkbox } from "@/shared/components/ui/Checkbox";
import { Input } from "@/shared/components/ui/Input";
import { Select } from "@/shared/components/ui/Select";
import { Switch } from "@/shared/components/ui/Switch";
import { Textarea } from "@/shared/components/ui/Textarea";

import {
  audienceRoles,
  emptyNoticeForm,
  noticeFormOf,
  noticeFormSchema,
  noticeLevelLabels,
  type NoticeFormValues,
} from "./notice-form";

interface NoticeEditorDialogProps {
  /** Undefined creates a notice. */
  notice: AdminNotice | undefined;
  canWrite: boolean;
  returnFocusRef: RefObject<HTMLElement | null>;
  onClose: () => void;
  onSubmit: (values: NoticeFormValues) => Promise<unknown>;
}

/** Mount per edit (with a key): the form takes its starting values once. */
export function NoticeEditorDialog({
  canWrite,
  notice,
  onClose,
  onSubmit,
  returnFocusRef,
}: NoticeEditorDialogProps): React.JSX.Element {
  const form = useZodForm<NoticeFormValues, NoticeFormValues>(
    noticeFormSchema,
    notice ? noticeFormOf(notice) : emptyNoticeForm,
  );
  const errors = form.formState.errors;
  const [title, body, level, pinned, linkUrl, linkLabel, roles, enabled] = form.watch([
    "title",
    "body",
    "level",
    "pinned",
    "link_url",
    "link_label",
    "audience_roles",
    "enabled",
  ]);
  const roleChoices = [
    ...audienceRoles,
    ...roles.filter((role) => !audienceRoles.some((known) => known === role)),
  ];
  const toggleRole = (role: string, checked: boolean): void => {
    const next = checked ? [...new Set([...roles, role])] : roles.filter((value) => value !== role);
    form.setValue("audience_roles", next, { shouldDirty: true });
  };
  return (
    <FormDialog
      open
      wide
      scrollBody
      form={form}
      returnFocusRef={returnFocusRef}
      title={notice ? "공지 수정" : "공지 작성"}
      description="사용자 콘솔의 공지 화면에 보이는 글입니다. 고정하면 모든 사용자의 화면 맨 위 띠에도 나타납니다."
      submitLabel={notice ? "수정 저장" : "공지 등록"}
      submitDisabled={!canWrite}
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
      onSubmit={onSubmit}
    >
      <div className="support-admin-preview" aria-label="띠 미리보기" role="group">
        <p className="support-admin-preview-label">
          {pinned ? "화면 맨 위 띠 미리보기" : "띠 미리보기 (고정을 켜야 실제로 띠에 나타납니다)"}
        </p>
        <NoticeBand
          preview
          title={title.trim() || "공지 제목"}
          level={level}
          linkUrl={linkUrl}
          linkLabel={linkLabel}
        />
      </div>

      <FormField label="제목" required error={errors.title?.message}>
        {(control) => (
          <Input {...control} {...form.register("title")} maxLength={supportLimits.noticeTitle} />
        )}
      </FormField>
      <FormField
        label="내용"
        required
        error={errors.body?.message}
        description={`일반 텍스트입니다. 줄바꿈은 그대로 보이고 주소는 링크가 되지 않습니다. ${String(body.length)} / ${String(supportLimits.noticeBody)}자`}
      >
        {(control) => <Textarea {...control} {...form.register("body")} rows={6} />}
      </FormField>

      <div className="support-admin-form-row">
        <FormField label="등급" description="띠와 배지의 색을 정합니다.">
          {(control) => (
            <Select {...control} {...form.register("level")}>
              {noticeLevels.map((value) => (
                <option key={value} value={value}>
                  {noticeLevelLabels[value]}
                </option>
              ))}
            </Select>
          )}
        </FormField>
        <div className="support-admin-switches">
          <Switch
            checked={pinned}
            label="상단 고정 (띠로 표시)"
            onCheckedChange={(checked) => form.setValue("pinned", checked, { shouldDirty: true })}
          />
          <Switch
            checked={enabled}
            label="게시 사용"
            onCheckedChange={(checked) => form.setValue("enabled", checked, { shouldDirty: true })}
          />
        </div>
      </div>

      <div className="support-admin-form-row">
        <FormField
          label="링크 주소"
          error={errors.link_url?.message}
          description="비워 둘 수 있습니다. https://, http:// 또는 /app/ 로 시작합니다."
        >
          {(control) => (
            <Input
              {...control}
              {...form.register("link_url")}
              placeholder="/app/console/docs"
              autoComplete="off"
            />
          )}
        </FormField>
        <FormField
          label="링크 이름"
          error={errors.link_label?.message}
          description="비우면 '자세히 보기'로 보입니다."
        >
          {(control) => <Input {...control} {...form.register("link_label")} autoComplete="off" />}
        </FormField>
      </div>

      <div className="support-admin-form-row">
        <FormField
          label="게시 시작 (한국 시간)"
          error={errors.starts_at?.message}
          description="비우면 저장 즉시 보입니다."
        >
          {(control) => <Input {...control} {...form.register("starts_at")} type="datetime-local" />}
        </FormField>
        <FormField
          label="게시 종료 (한국 시간)"
          error={errors.ends_at?.message}
          description="비우면 끝나지 않습니다."
        >
          {(control) => <Input {...control} {...form.register("ends_at")} type="datetime-local" />}
        </FormField>
      </div>

      <fieldset className="support-admin-roles">
        <legend>대상 역할</legend>
        <p className="field-description">
          {roles.length === 0
            ? "아무것도 고르지 않으면 모든 사용자에게 보입니다."
            : "고른 역할의 사용자에게만 보입니다."}
        </p>
        <div className="support-admin-role-grid">
          {roleChoices.map((role) => (
            <Checkbox
              key={role}
              checked={roles.includes(role)}
              onChange={(event) => toggleRole(role, event.target.checked)}
              label={managedRoleLabel(role)}
              description={<span className="mono">{role}</span>}
            />
          ))}
        </div>
      </fieldset>
    </FormDialog>
  );
}
