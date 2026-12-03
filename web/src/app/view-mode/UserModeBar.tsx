import { CircleHelp, Eye } from "lucide-react";

import { HeaderMenu } from "@/app/layouts/HeaderMenu";
import { Button } from "@/shared/components/ui/Button";
import { useLanguage, useT } from "@/shared/i18n";

import { useViewMode, viewAsMinimumVersion, viewRoleLabel } from "./view-mode";
import "./view-mode.css";

/**
 * The band above the header while an administrator views the console as a user: which
 * role, what that means for data and changes, and the way back. It stays on every
 * screen and cannot be dismissed, so the mode is never mistaken for the real thing.
 */
export function UserModeBar(): React.JSX.Element | null {
  const t = useT();
  const language = useLanguage();
  const view = useViewMode();
  if (!view.active) return null;
  const options = view.roles.some(({ id }) => id === view.role)
    ? view.roles
    : [{ id: view.role, label: view.role }, ...view.roles];
  const ownData = t("내 계정의 데이터로 보여 줍니다.", "It shows your own account's data.");
  return (
    <div className="view-mode-bar" role="region" aria-label={t("사용자 모드", "User mode")}>
      <Eye className="view-mode-icon" aria-hidden="true" />
      <strong className="view-mode-title" title={ownData}>
        <span className="view-mode-title-long">{t("사용자 모드로 보는 중", "Viewing as a user")}</span>
        <span className="view-mode-title-short">{t("사용자 모드", "User mode")}</span>
      </strong>
      <label className="view-mode-role">
        <span className="view-mode-role-label">{t("역할", "Role")}</span>
        <select
          aria-label={t("미리 볼 역할", "Role to preview")}
          value={view.role}
          disabled={view.preview === "unsupported"}
          onChange={(event) => view.setRole(event.target.value)}
        >
          {options.map(({ id, label }) => (
            <option key={id} value={id}>
              {viewRoleLabel(id, label, language)}
            </option>
          ))}
        </select>
      </label>
      <span className="view-mode-status" role="status">
        {view.preview === "loading"
          ? t("메뉴를 맞추는 중…", "Updating menu…")
          : view.preview === "unsupported"
            ? t(`역할 미리보기는 ${viewAsMinimumVersion}부터`, `Role preview needs ${viewAsMinimumVersion}`)
            : view.preview === "refused"
              ? t("이 역할은 미리 볼 수 없음", "Role cannot be previewed")
              : view.preview === "failed"
                ? t("역할 미리보기를 불러오지 못함", "Role preview failed to load")
                : ""}
      </span>
      <HeaderMenu
        className="view-mode-help"
        label={t("사용자 모드 안내", "About user mode")}
        icon={<CircleHelp aria-hidden="true" />}
      >
        <div className="popover-card view-mode-help-card">
          <strong>{t("사용자 모드란?", "What is user mode?")}</strong>
          <p>
            {t(
              "고른 역할의 사용자가 보는 메뉴와 화면을 그대로 보여 줍니다.",
              "It shows the menus and screens a user with the chosen role sees.",
            )}
          </p>
          <p>
            {ownData}{" "}
            {t(
              "다른 사용자로 로그인하거나 그 사람의 데이터를 보는 것이 아닙니다.",
              "You are not signed in as anyone else and see no one else's data.",
            )}
          </p>
          <p>
            {t(
              "여기서 하는 변경(예: API 키 만들기)은 내 계정에 그대로 적용됩니다.",
              "Changes you make here, such as creating an API key, apply to your own account.",
            )}
          </p>
          <p>
            {t(
              "관리자 권한은 그대로입니다. 관리자 화면은 관리자 모드로 돌아가면 다시 보입니다.",
              "Your administrator access is unchanged; admin screens return in admin mode.",
            )}
          </p>
          {view.preview === "unsupported" ? (
            <p className="view-mode-warning">
              {t(
                `역할 미리보기는 서버 ${viewAsMinimumVersion} 이상에서 쓸 수 있습니다. 지금은 내 권한에서 관리자 화면만 뺀 메뉴를 보여 줍니다.`,
                `Role preview needs server ${viewAsMinimumVersion} or later. For now the menu is yours without the admin screens.`,
              )}
            </p>
          ) : null}
          {view.preview === "refused" ? (
            <p className="view-mode-warning">
              {t(
                "이 역할은 미리 볼 수 없습니다. 다른 역할을 고르세요.",
                "This role cannot be previewed. Choose another role.",
              )}
            </p>
          ) : null}
        </div>
      </HeaderMenu>
      <Button className="view-mode-exit" size="small" variant="secondary" onClick={view.exit}>
        <span className="view-mode-title-long">{t("관리자 모드로 돌아가기", "Back to admin mode")}</span>
        <span className="view-mode-title-short">{t("관리자 모드", "Admin mode")}</span>
      </Button>
    </div>
  );
}
