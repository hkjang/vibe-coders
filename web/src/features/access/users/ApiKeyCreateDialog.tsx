import { useMemo, type RefObject } from "react";

import { srErrorMessage } from "@/features/access/sr/sr-errors";
import type { SrRecord } from "@/features/access/sr/sr-model";
import {
  adminSrRoute,
  issuedSrRecord,
  srNumberError,
  srRequiredOn,
  withSrNumberRule,
} from "@/features/access/sr/sr-rules";
import { useSrCheck } from "@/features/access/sr/use-sr-check";
import { apiClient } from "@/shared/api/client";
import type { CreateApiKeyBody } from "@/shared/api/domains/access";
import type { AdminSrCheckBody, SrPolicy } from "@/shared/api/domains/itsm-sr.schemas";
import { endpoints } from "@/shared/api/endpoints";
import { FormDialog } from "@/shared/components/form/FormDialog";
import { useZodForm } from "@/shared/components/form/use-zod-form";
import { InlineNotice } from "@/shared/components/ui/InlineNotice";
import { useMutationFeedback } from "@/shared/hooks/use-mutation-feedback";

import { keyExpiryISO } from "../key-expiry";
import { ApiKeyCreateFields } from "./ApiKeyCreateFields";
import { createKeySchema, emptyCreateKeyForm, splitList, type CreateKeyForm } from "./api-key-create-form";
import { accessKeys } from "./use-access-admin";

const access = endpoints.domains.access;
const routeId = "access.users";

export interface ApiKeyCreateDialogProps {
  returnFocusRef: RefObject<HTMLElement | null>;
  canWrite: boolean;
  writeReason?: string;
  /** The server's SR policy; absent before v0.86.189, when no SR is asked for. */
  srPolicy?: SrPolicy;
  /** The administrator token (or no authentication) issues on the `api` route. */
  adminToken: boolean;
  /** Throws when the screen, session or permission changed since the dialog opened. */
  assertCurrent: () => void;
  ownsResult: () => boolean;
  onClose: () => void;
  /** The one-time secret and the SR the server recorded (its normalised number). */
  onIssued: (secret: string, sr: SrRecord | undefined) => void;
}

/**
 * "API 키 발급": the form, the ITSM SR input with its pre-check, and the issue call. Loaded
 * when an administrator opens it (scripts/check-bundle-budget.mjs, INTERACTIVE_FEATURES).
 */
export function ApiKeyCreateDialog({
  returnFocusRef,
  canWrite,
  writeReason,
  srPolicy,
  adminToken,
  assertCurrent,
  ownsResult,
  onClose,
  onIssued,
}: ApiKeyCreateDialogProps): React.JSX.Element {
  // react-hook-form reads the resolver of each render, so the rule follows the policy.
  const createSchema = useMemo(
    () =>
      withSrNumberRule(createKeySchema, (values) =>
        srNumberError(
          values.sr_number,
          srPolicy,
          srRequiredOn(srPolicy, adminSrRoute({ role: values.role, adminToken })),
        ),
      ),
    [adminToken, srPolicy],
  );
  const createForm = useZodForm<CreateKeyForm, CreateKeyForm>(createSchema, emptyCreateKeyForm);
  const createKey = useMutationFeedback({
    observation: "save",
    ownsResult,
    mutate: (body: CreateApiKeyBody) => {
      assertCurrent();
      return apiClient.request(access.apiKeys.create, { body, routeId, retryUnauthorized: false });
    },
    invalidates: [accessKeys.apiKeys, accessKeys.users],
    successMessage: "API 키를 발급했습니다.",
    errorMessage: "API 키를 발급하지 못했습니다.",
    errorFormatter: srErrorMessage,
    onSuccess: (result) => onIssued(result.secret, issuedSrRecord(result.sr)),
  });
  const srChecker = useSrCheck(
    (body: AdminSrCheckBody) => {
      assertCurrent();
      return apiClient.request(access.apiKeys.srCheck, { body, routeId, retryUnauthorized: false });
    },
    () => ownsResult(),
  );

  return (
    <FormDialog
      form={createForm}
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
      returnFocusRef={returnFocusRef}
      title="API 키 발급"
      description="발급 후 비밀값은 한 번만 표시됩니다. 허용 IP와 모델 제한은 발급 시에만 설정할 수 있습니다."
      submitLabel="발급"
      submitDisabled={!canWrite}
      errorFormatter={srErrorMessage}
      onSubmit={async (values) => {
        const budget = Number(values.budget_limit_krw);
        const srNumber = srPolicy ? values.sr_number.trim() : "";
        await createKey.mutateAsync({
          name: values.name,
          ...(values.owner ? { owner: values.owner } : {}),
          ...(values.team ? { team: values.team } : {}),
          ...(values.role ? { role: values.role } : {}),
          ...(values.scopes.length > 0 ? { scopes: values.scopes } : {}),
          ...(values.allowed_ips ? { allowed_ips: splitList(values.allowed_ips) } : {}),
          ...(values.allowed_models ? { allowed_models: splitList(values.allowed_models) } : {}),
          ...(values.denied_models ? { denied_models: splitList(values.denied_models) } : {}),
          ...(Number.isFinite(budget) && budget > 0 ? { budget_limit_krw: budget } : {}),
          ...(values.expires_at ? { expires_at: keyExpiryISO(values.expires_at) } : {}),
          ...(srNumber ? { sr_number: srNumber } : {}),
        });
      }}
    >
      {!canWrite ? <InlineNotice tone="warning">{writeReason}</InlineNotice> : null}
      <ApiKeyCreateFields
        form={createForm}
        sr={
          srPolicy
            ? { policy: srPolicy, adminToken, checker: srChecker, checkDisabled: !canWrite }
            : undefined
        }
      />
    </FormDialog>
  );
}
