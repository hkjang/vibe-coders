import { useMemo, type RefObject } from "react";
import { useWatch } from "react-hook-form";
import { z } from "zod";
import type { CreateMeKeyBody } from "@/shared/api/domains/access";
import type { SrCheckBody, SrPolicy } from "@/shared/api/domains/itsm-sr.schemas";
import { srErrorMessage } from "@/features/access/sr/sr-errors";
import { srNumberError, withSrNumberRule } from "@/features/access/sr/sr-rules";
import { SrNumberField } from "@/features/access/sr/SrNumberField";
import type { useSrCheck } from "@/features/access/sr/use-sr-check";
import { meKeyScopeChoices } from "./me-key-scopes";
import { FormDialog } from "@/shared/components/form/FormDialog";
import { FormField } from "@/shared/components/form/FormField";
import { useZodForm } from "@/shared/components/form/use-zod-form";
import { Input } from "@/shared/components/ui/Input";
import { Checkbox } from "@/shared/components/ui/Checkbox";
import { InlineNotice } from "@/shared/components/ui/InlineNotice";
import { useAuth } from "@/app/auth/AuthProvider";
import { useViewMode } from "@/app/view-mode/view-mode";
import { keyExpiryISO, keyExpirySchema } from "../key-expiry";

const keyFormSchema = z.object({
  name: z.string().min(1, "키 이름을 입력하세요."),
  expires_at: keyExpirySchema,
  scopes: z.array(z.string()),
  sr_number: z.string(),
});
type KeyForm = z.infer<typeof keyFormSchema>;

interface Props {
  grantable: readonly string[];
  canWrite: boolean;
  returnFocusRef: RefObject<HTMLButtonElement | null>;
  onClose: () => void;
  onSubmit: (body: CreateMeKeyBody) => Promise<unknown>;
  /** The server's SR policy; absent before v0.86.189, when no SR is asked for. */
  srPolicy?: SrPolicy;
  srChecker?: ReturnType<typeof useSrCheck<SrCheckBody>>;
}
export function MeKeyCreateDialog({
  grantable,
  canWrite,
  returnFocusRef,
  onClose,
  onSubmit,
  srPolicy,
  srChecker,
}: Props): React.JSX.Element {
  // In user mode the screens see the previewed role, but the key is still issued to the
  // administrator's own account: say so, and start from the previewed role's scopes.
  const view = useViewMode();
  const previewScopes = useAuth().user?.scopes ?? [];
  const initialScopes = view.active ? grantable.filter((scope) => previewScopes.includes(scope)) : [];
  // A self-service key takes the `self_service` route, which `sr_policy.required` describes.
  // react-hook-form reads the resolver of each render, so the rule follows the policy.
  const schema = useMemo(
    () =>
      withSrNumberRule(keyFormSchema, (values) =>
        srNumberError(values.sr_number, srPolicy, srPolicy?.required ?? false),
      ),
    [srPolicy],
  );
  const form = useZodForm<KeyForm, KeyForm>(schema, {
    name: "",
    expires_at: "",
    scopes: initialScopes,
    sr_number: "",
  });
  const createScopes = form.watch("scopes");
  return (
    <FormDialog
      form={form}
      open
      submitDisabled={!canWrite}
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
      returnFocusRef={returnFocusRef}
      title="키 발급"
      description="비밀값은 발급 직후 한 번만 표시됩니다. 권한을 고르지 않으면 발급 시점에 내가 가진 권한으로 발급합니다. 역할 권한을 계속 상속하는 것은 아닙니다."
      submitLabel="발급"
      errorFormatter={srErrorMessage}
      onSubmit={async (values) => {
        const srNumber = srPolicy ? values.sr_number.trim() : "";
        await onSubmit({
          name: values.name,
          ...(values.scopes.length > 0 ? { scopes: values.scopes } : {}),
          ...(values.expires_at ? { expires_at: keyExpiryISO(values.expires_at) } : {}),
          ...(srNumber ? { sr_number: srNumber } : {}),
        });
      }}
    >
      {view.active ? (
        <InlineNotice tone="info" title="사용자 모드에서 발급합니다.">
          이 키는 보고 있는 역할의 사용자가 아니라 관리자 본인 계정
          {view.realUser?.email ? `(${view.realUser.email})` : ""}으로 발급되고, 아래에서 고른 권한을
          갖습니다. 미리 보는 역할이 가진 권한을 골라 두었습니다.
        </InlineNotice>
      ) : null}
      {srPolicy && srChecker ? (
        <MeSrField form={form} policy={srPolicy} checker={srChecker} checkDisabled={!canWrite} />
      ) : null}
      <FormField label="키 이름" required error={form.formState.errors.name?.message}>
        {(control) => <Input {...control} {...form.register("name")} />}
      </FormField>
      <FormField
        label="만료"
        description="브라우저의 현지 시각입니다. 비우면 무기한입니다."
        error={form.formState.errors.expires_at?.message}
      >
        {(control) => <Input {...control} type="datetime-local" {...form.register("expires_at")} />}
      </FormField>
      <fieldset>
        <legend>키 권한</legend>
        {grantable.length === 0 ? (
          <p className="access-note">
            선택할 수 있는 권한이 없습니다. 미선택 발급은 서버가 확인한 발급 시점의 내 권한을 사용합니다.
          </p>
        ) : (
          <div className="access-scope-grid">
            {meKeyScopeChoices(grantable).map(({ value: scope, label, description }) => (
              <Checkbox
                key={scope}
                label={label}
                description={description}
                checked={createScopes.includes(scope)}
                onChange={(event) => {
                  const current = form.getValues("scopes");
                  form.setValue(
                    "scopes",
                    event.target.checked
                      ? [...current, scope].sort()
                      : current.filter((item) => item !== scope),
                    { shouldDirty: true },
                  );
                }}
              />
            ))}
          </div>
        )}
      </fieldset>
    </FormDialog>
  );
}

function MeSrField({
  form,
  policy,
  checker,
  checkDisabled,
}: {
  form: ReturnType<typeof useZodForm<KeyForm, KeyForm>>;
  policy: SrPolicy;
  checker: ReturnType<typeof useSrCheck<SrCheckBody>>;
  checkDisabled: boolean;
}): React.JSX.Element {
  // Watched here so that typing re-renders only this field.
  const [value, scopes] = useWatch({ control: form.control, name: ["sr_number", "scopes"] });
  const srNumber = value.trim();
  return (
    <SrNumberField
      policy={policy}
      required={policy.required}
      registration={form.register("sr_number")}
      error={form.formState.errors.sr_number?.message}
      check={checker.view(
        (body) => body.sr_number === srNumber && (body.scopes ?? []).join(" ") === scopes.join(" "),
      )}
      checkDisabled={checkDisabled}
      onCheck={() => {
        const message = srNumberError(value, policy, true);
        if (message) {
          form.setError("sr_number", { type: "manual", message });
          return;
        }
        form.clearErrors("sr_number");
        const name = form.getValues("name").trim();
        checker.run({
          sr_number: srNumber,
          ...(name ? { name } : {}),
          ...(scopes.length > 0 ? { scopes } : {}),
        });
      }}
    />
  );
}
