// Three small pictures for the "시작하기" cards. Decorative: the card text names the link.

const base = {
  width: 20,
  height: 20,
  viewBox: "0 0 24 24",
  fill: "none",
  stroke: "currentColor",
  strokeWidth: 1.8,
  strokeLinecap: "round",
  strokeLinejoin: "round",
  "aria-hidden": true,
} as const;

export function KeyGlyph(): React.JSX.Element {
  return (
    <svg {...base}>
      <circle cx="8" cy="15" r="4" />
      <path d="m11 12 8-8m-3 3 2.5 2.5M14 9l2 2" />
    </svg>
  );
}

export function ChartGlyph(): React.JSX.Element {
  return (
    <svg {...base}>
      <path d="M4 20V10m6 10V4m6 16v-7m4 7H2" />
    </svg>
  );
}

export function ChatGlyph(): React.JSX.Element {
  return (
    <svg {...base}>
      <path d="M5 5h14a1 1 0 0 1 1 1v9a1 1 0 0 1-1 1h-7l-4 4v-4H5a1 1 0 0 1-1-1V6a1 1 0 0 1 1-1Z" />
      <path d="M8 9.5h8M8 12.5h5" />
    </svg>
  );
}
