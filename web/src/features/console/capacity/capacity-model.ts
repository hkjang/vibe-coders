import type { Translate } from "@/shared/i18n";

export const capacityHours = [24, 72, 168] as const;
export type CapacityHours = (typeof capacityHours)[number];

export function parseCapacityHours(value: string | null): CapacityHours {
  const parsed = Number(value);
  return capacityHours.find((hours) => hours === parsed) ?? 24;
}

export function capacityStatusLabel(status: string, t: Translate): string {
  switch (status) {
    case "healthy":
      return t("정상", "Healthy");
    case "degraded":
      return t("지연", "Degraded");
    case "down":
      return t("중단", "Down");
    default:
      return t("확인 불가", "Unknown");
  }
}
