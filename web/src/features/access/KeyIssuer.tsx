import { Link } from "react-router";

import { useAuth } from "@/app/auth/AuthProvider";
import {
  issuedAtTitle,
  issuedByAccount,
  keyIssueRoute,
  keyIssueRouteInfo,
  keyIssuerName,
  type KeyIssuerFields,
} from "@/features/access/key-issuer";
import { validAccountId } from "@/features/access/users/account-detail-model";
import type { ApiKeyPublic } from "@/shared/api/domains/access.schemas";
import { Badge } from "@/shared/components/ui/Badge";
import { containsPotentialSecret } from "@/shared/security/secrets";

export function KeyIssueRouteBadge({ row }: { row: Pick<ApiKeyPublic, "created_via"> }): React.JSX.Element {
  const info = keyIssueRouteInfo(keyIssueRoute(row));
  return <Badge tone={info.tone}>{info.label}</Badge>;
}

/**
 * Issuer cell for admin screens: the label captured at issue time, a link to the
 * issuer's account page when it is an account, and the issue-route badge.
 */
export function KeyIssuer({ row, linkAccount = true }: { row: KeyIssuerFields; linkAccount?: boolean }) {
  const { credentialPrefixes } = useAuth();
  const rawName = keyIssuerName(row);
  const name = containsPotentialSecret(rawName, credentialPrefixes) ? "보호된 값" : rawName;
  const linked = linkAccount && issuedByAccount(row) && validAccountId(row.created_by, credentialPrefixes);
  return (
    <span className="access-key-issuer" title={issuedAtTitle(row)}>
      {linked ? (
        <Link
          className="access-text-link"
          to={{
            pathname: "/access/users/accounts",
            search: `?${new URLSearchParams({ account_id: row.created_by }).toString()}`,
          }}
          aria-label={`발급자 ${name} 계정 상세 보기`}
        >
          {name}
        </Link>
      ) : (
        <span>{name}</span>
      )}{" "}
      <KeyIssueRouteBadge row={row} />
    </span>
  );
}
