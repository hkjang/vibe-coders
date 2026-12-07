import type { z } from "zod";

import type { IssuedSr, SrPolicy, SrRoute } from "@/shared/api/domains/itsm-sr.schemas";

import type { SrRecord } from "./sr-model";

// The ITSM SR number of the key issue forms (docs/ADMIN_GUIDE.md "ITSM SR 연동").
// The server decides; these helpers only explain and check before sending.

export const srDefaultLabel = "ITSM SR 번호";
/** The server refuses longer SR numbers (sr_invalid_format). */
export const srMaxLength = 64;

/**
 * The issue route the administrator's form takes, as the server decides it: a service
 * account key when the role is `service_account`, or a service account is given without a
 * user; the administrator token (and an unauthenticated management API) issues on the
 * `api` route; otherwise `admin_console`.
 */
export function adminSrRoute(options: {
  role: string;
  serviceAccountId?: string;
  userId?: string;
  adminToken?: boolean;
}): SrRoute {
  if (options.role.trim() === "service_account") return "service_account";
  if (options.serviceAccountId?.trim() && !options.userId?.trim()) return "service_account";
  return options.adminToken ? "api" : "admin_console";
}

/** Whether the route must carry an SR. A server without `sr_policy` never asks for one. */
export function srRequiredOn(policy: SrPolicy | undefined, route: SrRoute): boolean {
  return policy ? policy.required_routes.includes(route) : false;
}

const patternCache = new Map<string, RegExp | null>();

/**
 * The administrator's RE2 pattern as a browser expression, or null when the browser may
 * not read it the same way; then only the server checks the format. Unicode mode refuses
 * the escapes the two dialects spell differently (`\pL`, `\z`), so a pattern the browser
 * accepts means the same thing. `(?P<name>` is RE2's spelling of a named group, and a
 * leading `(?i)`-style flag group becomes the expression's flags.
 */
export function srPatternExpression(pattern: string): RegExp | null {
  const source = pattern.trim();
  if (!source) return null;
  const cached = patternCache.get(source);
  if (cached !== undefined) return cached;
  let expression: RegExp | null;
  const flags = /^\(\?([ims]+)\)/u.exec(source);
  try {
    expression = new RegExp(
      (flags ? source.slice(flags[0].length) : source).replaceAll("(?P<", "(?<"),
      `u${[...new Set(flags?.[1] ?? "")].join("")}`,
    );
  } catch {
    expression = null;
  }
  patternCache.set(source, expression);
  return expression;
}

/** Letters and digits of any script and - _ . / # : (what the server accepts). */
const srCharacters = /^[\p{L}\p{Nd}\-_./#:]+$/u;

/** The issue form's message for an SR number, or undefined when it may be sent. */
export function srNumberError(
  value: string,
  policy: SrPolicy | undefined,
  required: boolean,
): string | undefined {
  if (!policy) return undefined;
  const trimmed = value.trim();
  const label = policy.label || srDefaultLabel;
  if (!trimmed) return required ? `${label}: 키를 발급하려면 입력해야 합니다.` : undefined;
  if ([...trimmed].length > srMaxLength) return `${label}: ${srMaxLength}자 이하로 입력하세요.`;
  if (!srCharacters.test(trimmed))
    return `${label}: 영문·한글·숫자와 - _ . / # : 만 쓸 수 있습니다(공백 없이).`;
  const expression = srPatternExpression(policy.pattern);
  if (expression && !expression.test(trimmed))
    return `${label}: 형식이 맞지 않습니다.${policy.placeholder ? ` (${policy.placeholder})` : ""}`;
  return undefined;
}

/** Whether any SR number has the length and characters the server accepts, or a message. */
export function srNumberShapeProblem(value: string): string | undefined {
  const trimmed = value.trim();
  if (!trimmed) return "SR 번호를 입력하세요.";
  if ([...trimmed].length > srMaxLength) return `SR 번호는 ${srMaxLength}자 이하로 입력하세요.`;
  if (!srCharacters.test(trimmed))
    return "SR 번호에는 영문·한글·숫자와 - _ . / # : 만 쓸 수 있습니다(공백 없이).";
  return undefined;
}

export function issuedSrRecord(sr: IssuedSr | null | undefined): SrRecord | undefined {
  if (!sr) return undefined;
  return {
    number: sr.number,
    status: sr.status,
    checkedAt: sr.checked_at,
    fields: sr.fields,
    applied: sr.applied,
    message: sr.message,
  };
}

/** Whether an SR carries anything beyond its number and status: values read or applied. */
export function srHasDetails(record: SrRecord): boolean {
  if (record.fields.length > 0) return true;
  return Object.values(record.applied).some((value) =>
    Array.isArray(value) ? value.length > 0 : typeof value === "number" ? value > 0 : Boolean(value),
  );
}

/**
 * Adds a check of the SR number that depends on the other values (the role picks the
 * issue route) and on state read at submit time (the server's SR policy).
 */
export function withSrNumberRule<Schema extends z.ZodType<{ sr_number: string }>>(
  schema: Schema,
  srError: (values: z.output<Schema>) => string | undefined,
) {
  return schema.superRefine((values, context) => {
    const message = srError(values);
    if (message) context.addIssue({ code: "custom", path: ["sr_number"], message });
  });
}
