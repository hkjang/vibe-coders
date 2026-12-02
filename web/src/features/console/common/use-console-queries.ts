import { keepPreviousData, useQuery, type UseQueryResult } from "@tanstack/react-query";

import { useAuth } from "@/app/auth/AuthProvider";
import { apiClient } from "@/shared/api/client";
import {
  consoleCapacitySchema,
  consoleLimitsSchema,
  consoleLogsSchema,
  consoleRateLimitsSchema,
  consoleUsageSchema,
  type ConsoleCapacity,
  type ConsoleCapacityQuery,
  type ConsoleLimits,
  type ConsoleLogs,
  type ConsoleLogsQuery,
  type ConsoleRateLimits,
  type ConsoleUsage,
  type ConsoleUsageQuery,
} from "@/shared/api/domains/console-usage";
import { endpoints } from "@/shared/api/endpoints";
import { assertFeatureRead, featureOwnedKey } from "@/shared/hooks/use-feature-read-owner";
import { useRefreshInterval } from "@/shared/hooks/use-refresh-interval";

import { useConsoleRead } from "./console-read";

const api = endpoints.domains.consoleUsage;

/** Query key roots; the user and the read owner are appended by `useConsoleQuery`. */
export const consoleKeys = {
  all: ["console"] as const,
  usage: (query: ConsoleUsageQuery) => ["console", "usage", query] as const,
  logs: (query: ConsoleLogsQuery) => ["console", "logs", query] as const,
  limits: ["console", "limits"] as const,
  rateLimits: ["console", "rate-limits"] as const,
  capacity: (query: ConsoleCapacityQuery) => ["console", "capacity", query] as const,
};

interface ConsoleRequest {
  signal: AbortSignal;
  routeId: string;
  cache: "no-store";
}

/**
 * One read of the caller's own data. The key ends with the user and the read owner
 * of the screen, so a result never outlives the session or the screen that asked
 * for it; while a filter changes, the previous result stays on screen.
 */
export function useConsoleQuery<Result>(
  key: readonly unknown[],
  read: (request: ConsoleRequest) => Promise<Result>,
  enabled = true,
): UseQueryResult<Result> {
  const { owner, featureId } = useConsoleRead();
  const userId = useAuth().user?.id ?? "";
  const refetchInterval = useRefreshInterval();
  return useQuery({
    queryKey: featureOwnedKey([...key, userId], owner),
    enabled,
    retry: false,
    placeholderData: keepPreviousData,
    refetchInterval,
    refetchIntervalInBackground: false,
    queryFn: async ({ signal }) => {
      assertFeatureRead(owner, signal);
      const result = await read({ signal, routeId: featureId, cache: "no-store" });
      assertFeatureRead(owner, signal);
      return result;
    },
  });
}

/** Drops empty filters so equal requests share one cache entry. */
export function compactQuery<Query extends object>(query: Query): Query {
  return Object.fromEntries(
    Object.entries(query).filter(([, value]) => value !== undefined && value !== ""),
  ) as Query;
}

export function useConsoleUsageQuery(query: ConsoleUsageQuery, enabled = true): UseQueryResult<ConsoleUsage> {
  const compact = compactQuery(query);
  return useConsoleQuery(
    consoleKeys.usage(compact),
    async (request) =>
      consoleUsageSchema.parse(await apiClient.request(api.usage, { ...request, query: compact })),
    enabled,
  );
}

export function useConsoleLogsQuery(query: ConsoleLogsQuery): UseQueryResult<ConsoleLogs> {
  const compact = compactQuery(query);
  return useConsoleQuery(consoleKeys.logs(compact), async (request) =>
    consoleLogsSchema.parse(await apiClient.request(api.logs, { ...request, query: compact })),
  );
}

export function useConsoleLimitsQuery(): UseQueryResult<ConsoleLimits> {
  return useConsoleQuery(consoleKeys.limits, async (request) =>
    consoleLimitsSchema.parse(await apiClient.request(api.limits, request)),
  );
}

export function useConsoleRateLimitsQuery(): UseQueryResult<ConsoleRateLimits> {
  return useConsoleQuery(consoleKeys.rateLimits, async (request) =>
    consoleRateLimitsSchema.parse(await apiClient.request(api.rateLimits, request)),
  );
}

export function useConsoleCapacityQuery(query: ConsoleCapacityQuery): UseQueryResult<ConsoleCapacity> {
  return useConsoleQuery(consoleKeys.capacity(query), async (request) =>
    consoleCapacitySchema.parse(await apiClient.request(api.capacity, { ...request, query })),
  );
}
