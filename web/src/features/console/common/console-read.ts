import { createContext, useContext } from "react";

import type { FeatureReadOwner } from "@/shared/hooks/use-feature-read-owner";

export interface ConsoleRead {
  /** The console screen that owns the reads, e.g. `my.usage`. */
  featureId: string;
  owner: FeatureReadOwner;
}

export const ConsoleReadContext = createContext<ConsoleRead | null>(null);

/** The read lifetime of the console screen; every query of the screen is keyed by it. */
export function useConsoleRead(): ConsoleRead {
  const read = useContext(ConsoleReadContext);
  if (!read) throw new Error("Console read boundary is missing");
  return read;
}
