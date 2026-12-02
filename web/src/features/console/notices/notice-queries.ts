import { useQuery, useQueryClient, type UseQueryResult } from "@tanstack/react-query";

import { useAuth } from "@/app/auth/AuthProvider";
import { resolveFeature } from "@/config/migration-registry";
import { apiClient } from "@/shared/api/client";
import type { Notices } from "@/shared/api/domains/console-support";
import { withPathParams } from "@/shared/api/endpoint-factory";
import { endpoints } from "@/shared/api/endpoints";
import { useObservedMutation } from "@/shared/hooks/use-observed-mutation";

// Kept small on purpose: the shell's notice band imports this file.

const support = endpoints.domains.consoleSupport;
const routeId = "my.notices";

export const noticeKeys = { all: ["console", "notices"] as const };

/** Whether this account may read notices on this server at all. */
export function useNoticesAvailable(): boolean {
  const auth = useAuth();
  if (!auth.user?.id) return false;
  const feature = auth.features.find((candidate) => candidate.featureId === routeId);
  if (!feature) return false;
  const resolved = resolveFeature(feature, auth.user, auth.backendVersion);
  return resolved.permitted && resolved.reason !== "api_version";
}

export function useNoticesQuery(
  limit: number,
  options: { enabled?: boolean; staleTime?: number; refetchOnWindowFocus?: boolean } = {},
): UseQueryResult<Notices> {
  const auth = useAuth();
  return useQuery({
    queryKey: [...noticeKeys.all, auth.user?.id ?? "", limit],
    queryFn: ({ signal }) => apiClient.request(support.notices, { query: { limit }, signal, routeId }),
    enabled: options.enabled ?? true,
    staleTime: options.staleTime ?? 30_000,
    refetchOnWindowFocus: options.refetchOnWindowFocus ?? true,
    retry: false,
  });
}

/** Marks one notice read and updates every cached notice list without refetching. */
export function useMarkNoticeRead() {
  const client = useQueryClient();
  return useObservedMutation({
    // Reading a notice is not an operation worth an action record.
    observation: false,
    mutationFn: (id: string) =>
      apiClient.request(withPathParams(support.noticeRead, { id }), { routeId, retryUnauthorized: false }),
    onSuccess: (_result, id) => {
      client.setQueriesData<Notices>({ queryKey: noticeKeys.all }, (current) => {
        if (!current) return current;
        const target = current.rows.find((row) => row.id === id);
        if (!target || target.read) return current;
        return {
          ...current,
          rows: current.rows.map((row) => (row.id === id ? { ...row, read: true } : row)),
          unread: Math.max(current.unread - 1, 0),
        };
      });
    },
  });
}
