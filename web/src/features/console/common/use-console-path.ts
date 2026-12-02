import { useCallback } from "react";

import { useAuth } from "@/app/auth/AuthProvider";
import { featurePath, resolveFeature } from "@/config/migration-registry";

/**
 * The route of another console screen, or `undefined` when the user may not open
 * it — a link to a screen that would refuse them is never rendered.
 */
export function useConsolePath(): (featureId: string) => string | undefined {
  const { features, user, backendVersion, legacyFallback } = useAuth();
  return useCallback(
    (featureId: string) => {
      const feature = features.find((candidate) => candidate.featureId === featureId);
      if (!feature) return undefined;
      const effective = resolveFeature(feature, user, backendVersion, { legacyFallback });
      return effective.permitted && effective.status !== "hidden" && effective.status !== "legacy"
        ? featurePath(feature)
        : undefined;
    },
    [features, user, backendVersion, legacyFallback],
  );
}
