import type { srAppliedItems } from "./sr-format";

export function AppliedList({ items, label }: { items: ReturnType<typeof srAppliedItems>; label: string }) {
  return (
    <dl className="sr-values" aria-label={label}>
      {items.map((item) => (
        <div key={item.key}>
          <dt>{item.label}</dt>
          <dd>{item.value}</dd>
        </div>
      ))}
    </dl>
  );
}
