import type { ApiKeyPublic } from "@/shared/api/domains/access.schemas";
import { formatDateTime } from "@/shared/utils/format";

export type KeyIssuerFields = Pick<
  ApiKeyPublic,
  "created_at" | "created_by" | "created_by_label" | "created_via"
>;

/** An administrator whose account was not recorded (keys issued before v0.86.188). */
const adminUnknownLabel = "관리자 (발급 계정 기록 없음)";

const unknownRoute = { value: "unknown", label: "기록 없음", tone: "muted" } as const;

/** Issue routes in display order. Unknown or missing values read as "unknown". */
export const keyIssueRoutes = [
  { value: "admin_console", label: "관리자 콘솔", tone: "info" },
  { value: "self_service", label: "직접 발급", tone: "success" },
  { value: "rotation", label: "교체", tone: "muted" },
  { value: "service_account", label: "서비스 계정", tone: "info" },
  { value: "environment", label: "환경 변수", tone: "warning" },
  { value: "api", label: "관리 API", tone: "warning" },
  { value: "external", label: "외부 키", tone: "muted" },
  unknownRoute,
] as const;

export type KeyIssueRoute = (typeof keyIssueRoutes)[number]["value"];

export function keyIssueRoute(row: Pick<ApiKeyPublic, "created_via">): KeyIssueRoute {
  return keyIssueRoutes.find((route) => route.value === row.created_via)?.value ?? "unknown";
}

export function keyIssueRouteInfo(route: KeyIssueRoute) {
  return keyIssueRoutes.find((item) => item.value === route) ?? unknownRoute;
}

const personRoutes: readonly KeyIssueRoute[] = [
  "admin_console",
  "self_service",
  "rotation",
  "service_account",
];

/** True when created_by names a gateway account rather than a fixed marker. */
export function issuedByAccount(row: Pick<ApiKeyPublic, "created_by" | "created_via">): boolean {
  const by = row.created_by;
  return (
    personRoutes.includes(keyIssueRoute(row)) &&
    by !== "" &&
    by !== "anonymous" &&
    by !== "environment" &&
    !by.startsWith("admin_token:")
  );
}

/** Display name of the issuer, never empty. */
export function keyIssuerName(row: KeyIssuerFields): string {
  if (row.created_by_label) return row.created_by_label;
  if (issuedByAccount(row)) return row.created_by;
  const route = keyIssueRoute(row);
  if (route === "admin_console" || route === "service_account") return adminUnknownLabel;
  return keyIssueRouteInfo(route).label;
}

/** One-line issuer text for the key owner: "직접 발급", "관리자 홍길동", ... */
export function ownerIssuerText(row: KeyIssuerFields): string {
  const route = keyIssueRoute(row);
  switch (route) {
    case "self_service":
      return "직접 발급";
    case "rotation":
      return "직접 교체";
    case "admin_console":
    case "service_account":
      // /me/keys carries the label but not the issuer's account id.
      if (row.created_by_label && row.created_by_label !== adminUnknownLabel)
        return `관리자 ${row.created_by_label}`;
      return row.created_by ? `관리자 ${keyIssuerName(row)}` : adminUnknownLabel;
    case "unknown":
      return "기록 없음";
    default:
      return keyIssuerName(row);
  }
}

export function issuedAtTitle(row: Pick<ApiKeyPublic, "created_at">): string {
  return row.created_at
    ? `발급 시각 ${formatDateTime(row.created_at)} (${row.created_at})`
    : "발급 시각 기록 없음";
}

/** Text used by list search: issuer label, account and route label. */
export function keyIssuerSearchText(row: KeyIssuerFields): string {
  return [keyIssuerName(row), row.created_by, keyIssueRouteInfo(keyIssueRoute(row)).label].join(" ");
}

/** Issuer fields from an untyped key projection; non-strings read as missing. */
export function issuerFields(record: Record<string, unknown>): KeyIssuerFields {
  const field = (name: keyof KeyIssuerFields) => (typeof record[name] === "string" ? record[name] : "");
  return {
    created_at: field("created_at"),
    created_by: field("created_by"),
    created_by_label: field("created_by_label"),
    created_via: field("created_via"),
  };
}
