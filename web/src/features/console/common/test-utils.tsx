import type { ReactNode } from "react";

import { FeatureAccessContext } from "@/shared/feature-access/context";
import { usePreferences } from "@/shared/stores/preferences";
import { renderScreen } from "@/test/render";

/**
 * Renders a console screen the way its route does: inside the feature access
 * context of `featureId`. The auth context comes from the test's own `vi.mock`.
 */
export function renderConsole(ui: ReactNode, featureId: string, route = "/") {
  return renderScreen(
    <FeatureAccessContext.Provider value={{ featureId, readOnly: false, permitted: true, status: "preview" }}>
      {ui}
    </FeatureAccessContext.Provider>,
    { route },
  );
}

export function setLanguage(language: "ko" | "en"): void {
  usePreferences.setState({ language });
}
