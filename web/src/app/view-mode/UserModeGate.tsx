import { EyeOff } from "lucide-react";
import { Link } from "react-router";

import { useAuth } from "@/app/auth/AuthProvider";
import { resolveDefaultEntry } from "@/app/router/default-entry";
import { Button } from "@/shared/components/ui/Button";
import { useLanguage, useT } from "@/shared/i18n";

import { useViewMode, viewRoleLabel } from "./view-mode";

/**
 * Shown in user mode instead of a screen the previewed role cannot open. The
 * administrator still may open it; this only keeps the view honest and offers the
 * way back to admin mode, which shows the same address as an administrator.
 */
export function UserModeGate(): React.JSX.Element {
  const t = useT();
  const language = useLanguage();
  const view = useViewMode();
  const auth = useAuth();
  const role = view.roles.find(({ id }) => id === view.role);
  const home = resolveDefaultEntry(auth.defaultEntry, {
    features: auth.features,
    user: auth.user,
    backendVersion: auth.backendVersion,
    legacyFallback: auth.legacyFallback,
  });
  return (
    <section className="page-state view-mode-gate" role="alert">
      <EyeOff aria-hidden="true" />
      <h1>{t("사용자 모드에서는 볼 수 없는 화면입니다", "This screen is not available in user mode")}</h1>
      <p>
        {t(
          `${viewRoleLabel(view.role, role?.label, language)} 역할의 사용자는 이 화면을 열 수 없습니다. 관리자 화면을 보려면 관리자 모드로 전환하세요.`,
          `A user with the ${viewRoleLabel(view.role, role?.label, language)} role cannot open this screen. Switch to admin mode to see it.`,
        )}
      </p>
      <div className="state-actions">
        <Button variant="primary" onClick={view.exit}>
          {t("관리자 모드로 전환", "Switch to admin mode")}
        </Button>
        <Link className="button button-secondary button-default" to={home}>
          {t("사용자 홈으로", "Go to user home")}
        </Link>
      </div>
    </section>
  );
}
