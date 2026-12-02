import type { LanguagePreference } from "@/shared/stores/preferences";

import type { ConsoleIconName } from "./console-icons";
import type { NavigationItem } from "./use-navigation-items";

// The user console sidebar (docs/USER_CONSOLE_DESIGN.md §2): which screen sits where,
// its icon, and its English name. The server registry names screens in Korean; the
// names below are used when the display language is English.

interface ConsoleEntry {
  icon: ConsoleIconName;
  en: string;
}

const entries: Readonly<Record<string, ConsoleEntry>> = {
  "my.dashboard": { icon: "dashboard", en: "Dashboard" },
  "my.playground": { icon: "playground", en: "Playground" },
  "my.keys": { icon: "keys", en: "API keys" },
  "my.usage": { icon: "usage", en: "Usage" },
  "my.cost": { icon: "cost", en: "Cost" },
  "my.capacity": { icon: "capacity", en: "Capacity" },
  "my.logs": { icon: "logs", en: "Logs" },
  "my.spend_limits": { icon: "limits", en: "Spend limits" },
  "my.rate_limits": { icon: "rate", en: "Rate limits" },
  "my.notices": { icon: "notices", en: "Notices" },
  "my.feedback": { icon: "feedback", en: "Feedback" },
  "my.contact": { icon: "contact", en: "Contact us" },
  "my.docs": { icon: "docs", en: "Docs" },
};

const primaryIds = ["my.dashboard", "my.playground", "my.keys"];
const analyticsIds = ["my.usage", "my.cost", "my.capacity", "my.logs"];
const manageIds = ["my.spend_limits", "my.rate_limits"];
const supportIds = ["my.notices", "my.feedback", "my.contact"];
const docsId = "my.docs";

/** The registry group of the user console screens, as the administrator sidebar shows it. */
export const consoleGroup = "내 콘솔";

const groupNames: Readonly<Record<string, string>> = { [consoleGroup]: "My console" };

export function isConsoleFeature(featureId: string): boolean {
  return Object.hasOwn(entries, featureId);
}

export function consoleIcon(featureId: string): ConsoleIconName | undefined {
  return entries[featureId]?.icon;
}

/** A screen's name in the display language; screens without an English name stay Korean. */
export function featureTitle(
  feature: { featureId: string; title: string },
  language: LanguagePreference,
): string {
  return language === "en" ? (entries[feature.featureId]?.en ?? feature.title) : feature.title;
}

export function groupTitle(group: string, language: LanguagePreference): string {
  return language === "en" ? (groupNames[group] ?? group) : group;
}

export interface ConsoleNavigation {
  primary: NavigationItem[];
  analytics: NavigationItem[];
  manage: NavigationItem[];
  support: NavigationItem[];
  docs: NavigationItem | undefined;
  /** Every other screen the user may open, so nothing they could reach disappears. */
  more: NavigationItem[];
}

/** Places the permitted screens in the console sidebar. A screen that is not permitted is not in `items`. */
export function arrangeConsoleNavigation(items: readonly NavigationItem[]): ConsoleNavigation {
  const pick = (ids: readonly string[]): NavigationItem[] =>
    ids.flatMap((id) => {
      const item = items.find(({ feature }) => feature.featureId === id);
      return item ? [item] : [];
    });
  return {
    primary: pick(primaryIds),
    analytics: pick(analyticsIds),
    manage: pick(manageIds),
    support: pick(supportIds),
    docs: pick([docsId])[0],
    more: items.filter(({ feature }) => !isConsoleFeature(feature.featureId)),
  };
}

/**
 * Whether the shell shows the user console sidebar: the user is signed in without
 * `admin:read`, and the server offers at least one console screen. An older server
 * has none, and its users keep the sidebar they had.
 */
export function usesConsoleSidebar(
  user: { scopes: readonly string[] } | undefined,
  items: readonly NavigationItem[],
): boolean {
  if (!user || user.scopes.includes("admin:read")) return false;
  return items.some(({ feature }) => isConsoleFeature(feature.featureId));
}

const roleNames: Readonly<Record<string, string>> = {
  super_admin: "Super admin",
  admin: "Admin",
  developer: "Developer",
  team_manager: "Team manager",
  team_admin: "Team admin",
  service_account: "Service account",
  viewer: "Viewer",
};

/** A role in English: a known name, or the identifier with its underscores opened up. */
export function roleTitleEn(role: string | undefined): string {
  if (!role) return "Unknown";
  return roleNames[role] ?? role.replace(/_/gu, " ").replace(/^\w/u, (letter) => letter.toUpperCase());
}
