import type { ConsolePrice } from "@/shared/api/domains/console-usage";
import { Badge } from "@/shared/components/ui/Badge";
import { useLocaleFormat, useT } from "@/shared/i18n";

/** Input · output price per one million tokens, or "단가 미등록" when the server has no price. */
export function UnitPrice({
  price,
  kind,
}: {
  price: ConsolePrice | null;
  kind: "io" | "cached";
}): React.JSX.Element {
  const t = useT();
  const format = useLocaleFormat();
  if (!price) return <Badge tone="muted">{t("단가 미등록", "No price")}</Badge>;
  return kind === "io" ? (
    <span className="console-price">
      {format.krw(price.input_krw_per_1m)} · {format.krw(price.output_krw_per_1m)}
    </span>
  ) : (
    <span className="console-price">{format.krw(price.cached_input_krw_per_1m)}</span>
  );
}

/** A model name with its provider underneath. */
export function ModelName({ model, provider }: { model: string; provider?: string }): React.JSX.Element {
  return (
    <span className="console-model">
      <span className="console-model-name">{model}</span>
      {provider ? <small>{provider}</small> : null}
    </span>
  );
}

/** A key name with its prefix underneath; the secret is never part of a response. */
export function KeyName({ name, prefix }: { name: string; prefix?: string }): React.JSX.Element {
  const t = useT();
  return (
    <span className="console-model">
      <span className="console-model-name">{name || t("이름 없는 키", "Unnamed key")}</span>
      {prefix ? <small className="mono">{prefix}…</small> : null}
    </span>
  );
}
