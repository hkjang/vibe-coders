import { AlertTriangle, CheckCircle2, Info, OctagonAlert, Pin, X } from "lucide-react";
import { Link } from "react-router";

import { useT } from "@/shared/i18n";

import { noticeLevelLabel, noticeTone, safeNoticeLink, type NoticeTone } from "./notice-model";
import "./notice-band.css";

const icons: Readonly<Record<NoticeTone, React.JSX.Element>> = {
  danger: <OctagonAlert aria-hidden="true" />,
  info: <Info aria-hidden="true" />,
  success: <CheckCircle2 aria-hidden="true" />,
  warning: <AlertTriangle aria-hidden="true" />,
};

export interface NoticeBandProps {
  title: string;
  level: string;
  linkUrl?: string;
  linkLabel?: string;
  /** Omit for a preview that cannot be dismissed. */
  onDismiss?: () => void;
  /** A preview is not announced and its link does not navigate. */
  preview?: boolean;
}

/** The slim band itself, without data: used by the shell banner and the admin preview. */
export function NoticeBand({
  level,
  linkLabel,
  linkUrl,
  onDismiss,
  preview = false,
  title,
}: NoticeBandProps): React.JSX.Element {
  const t = useT();
  const tone = noticeTone(level);
  const link = linkUrl ? safeNoticeLink(linkUrl) : undefined;
  const label = linkLabel?.trim() || t("자세히 보기", "Learn more");
  return (
    <div
      className="notice-band"
      data-tone={tone}
      role={preview ? undefined : tone === "danger" ? "alert" : "status"}
      aria-label={preview ? undefined : t("고정 공지", "Pinned notice")}
    >
      {icons[tone]}
      <p className="notice-band-text">
        <span className="notice-band-level">
          <Pin aria-hidden="true" />
          {noticeLevelLabel(level, t)}
        </span>
        <strong>{title}</strong>
        {link ? (
          preview ? (
            <span className="notice-band-link">{label}</span>
          ) : link.kind === "internal" ? (
            <Link className="notice-band-link" to={link.to}>
              {label}
            </Link>
          ) : (
            <a className="notice-band-link" href={link.href} target="_blank" rel="noopener noreferrer">
              {label}
            </a>
          )
        ) : null}
      </p>
      {onDismiss ? (
        <button
          type="button"
          className="notice-band-dismiss"
          aria-label={t("공지 닫기 (읽음으로 표시)", "Dismiss notice (mark as read)")}
          onClick={onDismiss}
        >
          <X aria-hidden="true" />
        </button>
      ) : null}
    </div>
  );
}
