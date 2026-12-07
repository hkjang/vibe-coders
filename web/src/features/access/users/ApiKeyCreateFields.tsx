import { useWatch, type UseFormReturn } from "react-hook-form";
import { adminSrRoute, srNumberError, srRequiredOn } from "@/features/access/sr/sr-rules";
import { SrNumberField } from "@/features/access/sr/SrNumberField";
import type { useSrCheck } from "@/features/access/sr/use-sr-check";
import { apiKeyScopeChoices } from "@/features/access/users/api-key-scopes";
import type { CreateKeyForm } from "@/features/access/users/api-key-create-form";
import type { AdminSrCheckBody, SrPolicy } from "@/shared/api/domains/itsm-sr.schemas";
import { FormField } from "@/shared/components/form/FormField";
import { Checkbox } from "@/shared/components/ui/Checkbox";
import { Input } from "@/shared/components/ui/Input";

/** The SR input of the form; absent when the server has no SR policy (before v0.86.189). */
export interface ApiKeyCreateSr {
  policy: SrPolicy;
  /** The administrator token (or no authentication) issues on the `api` route. */
  adminToken: boolean;
  checker: ReturnType<typeof useSrCheck<AdminSrCheckBody>>;
  checkDisabled: boolean;
}

function AdminSrField({ form, sr }: { form: UseFormReturn<CreateKeyForm>; sr: ApiKeyCreateSr }) {
  // Watched here, not in the panel: typing re-renders this field, not the key table.
  const [role, value, scopes] = useWatch({ control: form.control, name: ["role", "sr_number", "scopes"] });
  const required = srRequiredOn(sr.policy, adminSrRoute({ role, adminToken: sr.adminToken }));
  const srNumber = value.trim();
  // A result answers one SR, role (the issue route) and set of scopes.
  const check = sr.checker.view(
    (body) =>
      body.sr_number === srNumber &&
      (body.role ?? "") === role.trim() &&
      (body.scopes ?? []).join(" ") === scopes.join(" "),
  );
  return (
    <SrNumberField
      policy={sr.policy}
      required={required}
      registration={form.register("sr_number")}
      error={form.formState.errors.sr_number?.message}
      check={check}
      checkDisabled={sr.checkDisabled}
      onCheck={() => {
        const message = srNumberError(value, sr.policy, true);
        if (message) {
          form.setError("sr_number", { type: "manual", message });
          return;
        }
        form.clearErrors("sr_number");
        const name = form.getValues("name").trim();
        sr.checker.run({
          sr_number: srNumber,
          ...(name ? { name } : {}),
          ...(role.trim() ? { role: role.trim() } : {}),
          ...(scopes.length > 0 ? { scopes } : {}),
        });
      }}
    />
  );
}

export function ApiKeyCreateFields({
  form: createForm,
  sr,
}: {
  form: UseFormReturn<CreateKeyForm>;
  sr?: ApiKeyCreateSr;
}): React.JSX.Element {
  const createScopes = createForm.watch("scopes");
  return (
    <>
      {sr ? <AdminSrField form={createForm} sr={sr} /> : null}
      <FormField label="이름" required error={createForm.formState.errors.name?.message}>
        {(control) => <Input {...control} {...createForm.register("name")} />}
      </FormField>
      <FormField label="소유자">
        {(control) => <Input {...control} {...createForm.register("owner")} />}
      </FormField>
      <FormField label="팀">{(control) => <Input {...control} {...createForm.register("team")} />}</FormField>
      <FormField
        label="역할"
        description={
          sr
            ? "비우면 기본 역할을 사용합니다. service_account 는 서비스 계정 키로 발급되어 SR 필수 여부도 서비스 계정 기준을 따릅니다."
            : "비우면 기본 역할을 사용합니다."
        }
      >
        {(control) => <Input {...control} {...createForm.register("role")} />}
      </FormField>
      <FormField
        label="허용 IP"
        description="쉼표 또는 공백으로 구분합니다. 비우면 IP 제한이 없습니다. 발급 후에는 바꿀 수 없습니다."
      >
        {(control) => <Input {...control} {...createForm.register("allowed_ips")} />}
      </FormField>
      <FormField label="허용 모델" description="쉼표 또는 공백으로 구분합니다.">
        {(control) => <Input {...control} {...createForm.register("allowed_models")} />}
      </FormField>
      <FormField label="차단 모델" description="쉼표 또는 공백으로 구분합니다.">
        {(control) => <Input {...control} {...createForm.register("denied_models")} />}
      </FormField>
      <FormField
        label="요청별 예상 비용 상한(원)"
        description="누적 월 예산이 아닙니다. 비우거나 0이면 이 키의 요청별 비용 상한을 설정하지 않습니다."
        error={createForm.formState.errors.budget_limit_krw?.message}
      >
        {(control) => (
          <Input {...control} type="number" min={0} step="any" {...createForm.register("budget_limit_krw")} />
        )}
      </FormField>
      <FormField
        label="만료"
        description="브라우저의 현지 시각입니다. 비우면 무기한입니다."
        error={createForm.formState.errors.expires_at?.message}
      >
        {(control) => <Input {...control} type="datetime-local" {...createForm.register("expires_at")} />}
      </FormField>
      <fieldset>
        <legend>허용 권한</legend>
        <p className="access-note">선택하지 않으면 발급 시 역할의 기본 권한을 적용합니다.</p>
        <div className="access-scope-grid">
          {apiKeyScopeChoices([]).map(({ value: scope, label, description }) => (
            <Checkbox
              key={scope}
              label={label}
              description={description}
              checked={createScopes.includes(scope)}
              onChange={(event) => {
                const current = createForm.getValues("scopes");
                createForm.setValue(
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
      </fieldset>
    </>
  );
}
