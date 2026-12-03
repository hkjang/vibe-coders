import type { ConsoleLimits, ConsoleQuota } from "@/shared/api/domains/console-usage";
import type { Translate } from "@/shared/i18n";

/** Whether anything limits the caller: a quota, a team budget, or a ceiling on a key. */
export function hasAnyLimit(limits: Pick<ConsoleLimits, "quotas" | "team_budgets">): boolean {
  return limits.quotas.length > 0 || limits.team_budgets.length > 0;
}

/** "전체", "팀 platform", "API 키 노트북", "IP 10.0.0.1". */
export function quotaScopeLabel(quota: Pick<ConsoleQuota, "scope" | "scope_label">, t: Translate): string {
  const name = quota.scope_label ? ` ${quota.scope_label}` : "";
  switch (quota.scope) {
    case "global":
      return t("전체 사용자", "Everyone") + (name ? ` ·${name}` : "");
    case "team":
      return t(`팀${name}`, `Team${name}`);
    case "api_key":
      return t(`API 키${name}`, `API key${name}`);
    case "ip":
      return `IP${name}`;
    case "user":
      return t("내 계정 · 모든 키 합계", "My account · all keys together");
    default:
      return quota.scope_label || quota.scope || t("한도", "Limit");
  }
}

export function quotaPeriodLabel(period: string, t: Translate): string {
  if (period === "daily") return t("일간", "Daily");
  if (period === "monthly") return t("월간", "Monthly");
  return period || t("기간 미정", "No period");
}

/** A known block reason in words; an unknown code is shown as it came. */
export function blockReasonLabel(reason: string, t: Translate): string {
  switch (reason) {
    case "quota_exceeded":
      return t("사용량 한도 초과", "Usage limit exceeded");
    case "budget_exceeded":
      return t("예산 초과", "Budget exceeded");
    case "rate_limit_exceeded":
      return t("속도 제한 초과", "Rate limit exceeded");
    case "model_not_allowed":
      return t("허용되지 않은 모델", "Model not allowed");
    case "policy":
    case "policy_blocked":
      return t("정책 차단", "Blocked by policy");
    case "":
      return "—";
    default:
      return reason;
  }
}
