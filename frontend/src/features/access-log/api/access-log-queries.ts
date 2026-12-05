import { useCallback } from "react";
import {
  useInfiniteQuery,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";
import { apiClient } from "@/lib/api-client";
import {
  hostAccessLogPath,
  hostNamed,
  hostQueryKey,
  useStableHost,
} from "@/lib/host-api";
import type { HostRef } from "@/lib/host-ref";
import type { AccessLogPage, AccessLogStats } from "../types/access-log";

/** Proxmox's page size (AccessLogView.js pageSize). */
export const ACCESS_LOG_PAGE = 500;
/** How often live mode asks for newer requests (AccessLogView.js liveInterval). */
export const LIVE_MS = 3000;
/** Live mode starts over after this many new requests (liveLimit). */
export const LIVE_LIMIT = 5000;

/**
 * The access log's query key. A node's sits outside ["clusters", …], which
 * inventory events invalidate: the pages are a read the view builds on, and a
 * new read starts only when `key` changes.
 */
function accessLogKey(host: HostRef, ...rest: readonly unknown[]) {
  return host.kind === "pve-node"
    ? ["node-access-log", host.clusterId, host.node, ...rest]
    : hostQueryKey(host, "access-log", ...rest);
}

/**
 * The log from its newest request, paged back through next-cursor. `filters`
 * is the route's query (accessLogParams); `restart` counts the starts over, so
 * live mode can begin again.
 */
export function useAccessLog(
  host: HostRef,
  filters: URLSearchParams,
  restart: number,
) {
  const stable = useStableHost(host);
  return useInfiniteQuery({
    queryKey: accessLogKey(stable, filters.toString(), restart),
    initialPageParam: "",
    queryFn: ({ pageParam }) => {
      const q = new URLSearchParams(filters);
      q.set("limit", String(ACCESS_LOG_PAGE));
      if (pageParam !== "") q.set("cursor", pageParam);
      return apiClient.get<AccessLogPage>(hostAccessLogPath(stable, "", q));
    },
    getNextPageParam: (last) => last["next-cursor"],
    enabled: hostNamed(stable),
    staleTime: Infinity,
    gcTime: 0,
    refetchOnWindowFocus: false,
  });
}

/** The newer requests live mode follows with, read once each (after=head-cursor). */
export function useAccessLogReader(host: HostRef) {
  const queryClient = useQueryClient();
  const stable = useStableHost(host);
  return useCallback(
    (query: URLSearchParams) =>
      queryClient.query({
        queryKey: accessLogKey(stable, "read", query.toString()),
        queryFn: () =>
          apiClient.get<AccessLogPage>(hostAccessLogPath(stable, "", query)),
        staleTime: 0,
        gcTime: 0,
      }),
    [queryClient, stable],
  );
}

/**
 * The statistics over `filters` (the route's query, accessLogParams), read
 * while `enabled`: a window's read, kept for its filters and not refetched.
 */
export function useAccessLogStats(
  host: HostRef,
  filters: URLSearchParams,
  enabled: boolean,
) {
  const stable = useStableHost(host);
  // Proxmox's window lists the top 25 of each table.
  const query = new URLSearchParams(filters);
  query.set("top", "25");
  return useQuery({
    queryKey: accessLogKey(stable, "stats", query.toString()),
    queryFn: () =>
      apiClient.get<AccessLogStats>(hostAccessLogPath(stable, "stats", query)),
    enabled: enabled && hostNamed(stable),
    staleTime: Infinity,
    gcTime: 0,
    refetchOnWindowFocus: false,
  });
}
