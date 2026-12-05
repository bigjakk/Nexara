import { useQuery } from "@tanstack/react-query";
import { apiClient } from "@/lib/api-client";
import { hostAptHistoryPath, hostNamed, hostQueryKey } from "@/lib/host-api";
import type { HostRef } from "@/lib/host-ref";
import type { AptHistoryEntry } from "../types/apt-history";

/**
 * The query key of a host's apt history reads. A node's sits outside
 * ["clusters", …], which inventory events invalidate: the history and its
 * changelogs do not change with the inventory.
 */
function aptKey(host: HostRef, ...rest: readonly unknown[]) {
  return host.kind === "pve-node"
    ? ["node-apt-history", host.clusterId, host.node, ...rest]
    : hostQueryKey(host, "apt-history", ...rest);
}

/** How often the history is read again while a transaction runs (APTHistory.js pollRunning). */
const RUNNING_MS = 5000;

/**
 * Every transaction of the host's apt log. Proxmox filters in the browser, so
 * the whole log is read, and read again every few seconds while the newest
 * transaction still runs.
 */
export function useAptHistory(host: HostRef) {
  return useQuery({
    queryKey: aptKey(host, "history"),
    queryFn: () =>
      apiClient.list<AptHistoryEntry>(
        hostAptHistoryPath(host, new URLSearchParams()),
      ),
    enabled: hostNamed(host),
    refetchInterval: (query) =>
      query.state.data?.some((e) => e.running === true) ? RUNNING_MS : false,
  });
}
