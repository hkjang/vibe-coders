import { Badge } from "@/shared/components/ui/Badge";

// Where an account's primary team came from (server field team_source).
const teamSources: Readonly<Record<string, { label: string; tone: "info" | "muted"; title: string }>> = {
  sso_department: {
    label: "부서 속성(SSO)",
    tone: "info",
    title: "Keycloak 사용자 속성 department에서 왔습니다. 로그인할 때마다 다시 맞춰집니다.",
  },
  sso_groups: {
    label: "그룹(SSO)",
    tone: "info",
    title: "Keycloak 그룹 클레임(/teams/…)에서 왔습니다. 로그인할 때마다 다시 맞춰집니다.",
  },
  manual: { label: "관리자 지정", tone: "muted", title: "관리자가 지정한 팀입니다." },
};

export function TeamSourceBadge({ source }: { source?: string }): React.JSX.Element | null {
  const entry = source ? teamSources[source] : undefined;
  if (!entry) return null;
  return (
    <Badge tone={entry.tone} title={entry.title} className="team-source-badge">
      {entry.label}
    </Badge>
  );
}
