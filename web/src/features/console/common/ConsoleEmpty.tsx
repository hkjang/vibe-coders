import type { ReactNode } from "react";

interface ConsoleEmptyProps {
  title: string;
  description?: ReactNode;
  actions?: ReactNode;
  /** 2 directly under the page heading (the default), 3 inside a titled section. */
  level?: 2 | 3;
}

/**
 * "Nothing here yet", with what would change that. The shared empty state always
 * uses a third-level heading; console screens show this right under their title,
 * so the heading level is chosen to keep the outline in order.
 */
export function ConsoleEmpty({
  title,
  description,
  actions,
  level = 2,
}: ConsoleEmptyProps): React.JSX.Element {
  const Heading = level === 2 ? "h2" : "h3";
  return (
    <div className="empty-state console-empty" role="status">
      <svg
        viewBox="0 0 24 24"
        fill="none"
        stroke="currentColor"
        strokeWidth="1.6"
        strokeLinecap="round"
        strokeLinejoin="round"
        aria-hidden="true"
      >
        <path d="M4 13.5 6.5 5h11L20 13.5V18a1 1 0 0 1-1 1H5a1 1 0 0 1-1-1v-4.5Z" />
        <path d="M4 13.5h4.5l1 2.5h5l1-2.5H20" />
      </svg>
      <Heading>{title}</Heading>
      {description ? <p>{description}</p> : null}
      {actions ? <div className="empty-state-actions">{actions}</div> : null}
    </div>
  );
}
