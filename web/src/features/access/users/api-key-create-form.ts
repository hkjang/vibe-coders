import { z } from "zod";
import { keyExpirySchema } from "../key-expiry";

// The "API 키 발급" form, loaded with its dialog (ApiKeyCreateDialog).

export const createKeySchema = z.object({
  name: z.string().min(1, "키 이름을 입력하세요."),
  owner: z.string(),
  team: z.string(),
  role: z.string(),
  allowed_ips: z.string(),
  allowed_models: z.string(),
  denied_models: z.string(),
  budget_limit_krw: z
    .string()
    .refine(
      (value) => value.trim() === "" || (Number.isFinite(Number(value)) && Number(value) >= 0),
      "0 이상의 올바른 금액을 입력하세요.",
    ),
  expires_at: keyExpirySchema,
  scopes: z.array(z.string()),
  sr_number: z.string(),
});
export type CreateKeyForm = z.infer<typeof createKeySchema>;

export const emptyCreateKeyForm: CreateKeyForm = {
  name: "",
  owner: "",
  team: "",
  role: "",
  allowed_ips: "",
  allowed_models: "",
  denied_models: "",
  budget_limit_krw: "",
  expires_at: "",
  scopes: [],
  sr_number: "",
};

export function splitList(value: string): string[] {
  return value
    .split(/[\s,]+/u)
    .map((item) => item.trim())
    .filter(Boolean);
}
