import { RotateCcw } from "lucide-react";

import type { PlaygroundKey, PlaygroundModel } from "@/shared/api/domains/console-playground";
import { FormField } from "@/shared/components/form/FormField";
import { Badge } from "@/shared/components/ui/Badge";
import { Button } from "@/shared/components/ui/Button";
import { Input } from "@/shared/components/ui/Input";
import { Select } from "@/shared/components/ui/Select";
import { Textarea } from "@/shared/components/ui/Textarea";
import { useLocaleFormat, useT } from "@/shared/i18n";

import {
  chatSettingBounds,
  defaultChatSettings,
  isDefaultSettings,
  type TunableSettings,
} from "./use-playground-chat";

interface SettingsPanelProps {
  models: readonly PlaygroundModel[];
  keys: readonly PlaygroundKey[];
  model: string;
  keyId: string;
  settings: TunableSettings;
  disabled: boolean;
  onModel: (model: string) => void;
  onKey: (keyId: string) => void;
  onSettings: (settings: TunableSettings) => void;
}

function clamp(value: number, bounds: { min: number; max: number }): number {
  return Math.min(Math.max(value, bounds.min), bounds.max);
}

/** Model, key and sampling settings. The same content fills the side panel and the mobile sheet. */
export function SettingsPanel({
  disabled,
  keyId,
  keys,
  model,
  models,
  onKey,
  onModel,
  onSettings,
  settings,
}: SettingsPanelProps): React.JSX.Element {
  const t = useT();
  const format = useLocaleFormat();
  const selected = models.find((candidate) => candidate.id === model);
  const set = <Key extends keyof TunableSettings>(key: Key, value: TunableSettings[Key]): void =>
    onSettings({ ...settings, [key]: value });
  return (
    <div className="playground-settings-body">
      <FormField label={t("모델", "Model")}>
        {(control) => (
          <Select
            {...control}
            value={model}
            disabled={disabled || models.length === 0}
            onChange={(event) => onModel(event.target.value)}
          >
            {models.map((candidate) => (
              <option key={candidate.id} value={candidate.id}>
                {candidate.id}
              </option>
            ))}
          </Select>
        )}
      </FormField>
      {selected ? (
        <div className="playground-model-facts">
          {selected.provider ? <Badge tone="muted">{selected.provider}</Badge> : null}
          {selected.tags.slice(0, 4).map((tag) => (
            <Badge key={tag} tone="info">
              {tag}
            </Badge>
          ))}
          <p>
            {selected.price
              ? t(
                  `1M 토큰당 입력 ${format.krw(selected.price.input_krw_per_1m)} · 출력 ${format.krw(selected.price.output_krw_per_1m)}`,
                  `${format.krw(selected.price.input_krw_per_1m)} in · ${format.krw(selected.price.output_krw_per_1m)} out per 1M tokens`,
                )
              : t("단가 정보 없음", "Price unknown")}
          </p>
        </div>
      ) : null}

      {keys.length > 1 ? (
        <FormField
          label={t("API 키", "API key")}
          description={t(
            "이 키의 권한과 한도로 요청하고, 사용량도 이 키에 기록됩니다.",
            "Requests use this key's scopes and limits, and usage is recorded on it.",
          )}
        >
          {(control) => (
            <Select
              {...control}
              value={keyId}
              disabled={disabled}
              onChange={(event) => onKey(event.target.value)}
            >
              <option value="">{t("자동 (최근에 쓴 키)", "Automatic (most recently used)")}</option>
              {keys.map((key) => (
                <option key={key.key_id} value={key.key_id}>
                  {key.name || key.key_id}
                  {key.prefix ? ` (${key.prefix}…)` : ""}
                </option>
              ))}
            </Select>
          )}
        </FormField>
      ) : null}

      <FormField
        label={t("시스템 프롬프트", "System prompt")}
        description={t(
          "모델의 역할과 말투를 정합니다. 비워 둘 수 있습니다.",
          "Sets the model's role and tone. Optional.",
        )}
      >
        {(control) => (
          <Textarea
            {...control}
            rows={4}
            value={settings.system}
            disabled={disabled}
            onChange={(event) => set("system", event.target.value)}
          />
        )}
      </FormField>

      <FormField
        label={t("온도 (temperature)", "Temperature")}
        description={t(
          "낮을수록 일정하고, 높을수록 다양합니다.",
          "Lower is steadier, higher is more varied.",
        )}
      >
        {(control) => (
          <div className="playground-range">
            <input
              {...control}
              type="range"
              min={chatSettingBounds.temperature.min}
              max={chatSettingBounds.temperature.max}
              step={chatSettingBounds.temperature.step}
              value={settings.temperature}
              disabled={disabled}
              onChange={(event) =>
                set("temperature", clamp(Number(event.target.value), chatSettingBounds.temperature))
              }
            />
            <output htmlFor={control.id}>{settings.temperature.toFixed(1)}</output>
          </div>
        )}
      </FormField>

      <FormField
        label="Top P"
        description={t(
          "확률 상위 몇 %의 토큰에서 고를지 정합니다.",
          "The share of most likely tokens to sample from.",
        )}
      >
        {(control) => (
          <div className="playground-range">
            <input
              {...control}
              type="range"
              min={chatSettingBounds.topP.min}
              max={chatSettingBounds.topP.max}
              step={chatSettingBounds.topP.step}
              value={settings.topP}
              disabled={disabled}
              onChange={(event) => set("topP", clamp(Number(event.target.value), chatSettingBounds.topP))}
            />
            <output htmlFor={control.id}>{settings.topP.toFixed(2)}</output>
          </div>
        )}
      </FormField>

      <FormField
        label={t("최대 출력 토큰", "Max output tokens")}
        description={t("답변 길이의 상한입니다.", "The upper bound of the answer's length.")}
      >
        {(control) => (
          <Input
            {...control}
            type="number"
            inputMode="numeric"
            min={chatSettingBounds.maxTokens.min}
            max={chatSettingBounds.maxTokens.max}
            step={chatSettingBounds.maxTokens.step}
            value={settings.maxTokens}
            disabled={disabled}
            onChange={(event) => {
              const value = Math.trunc(Number(event.target.value));
              if (Number.isFinite(value) && value > 0)
                set("maxTokens", clamp(value, chatSettingBounds.maxTokens));
            }}
          />
        )}
      </FormField>

      <Button
        size="small"
        disabled={disabled || isDefaultSettings(settings)}
        onClick={() => onSettings({ ...defaultChatSettings })}
      >
        <RotateCcw aria-hidden="true" /> {t("기본값으로", "Reset to defaults")}
      </Button>
    </div>
  );
}
