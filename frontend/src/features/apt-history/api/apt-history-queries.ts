import { useQuery } from "@tanstack/react-query";
import { apiClient } from "@/lib/api-client";
import {
  hostAptHistoryPath,
  hostAptTransactionPath,
  hostNamed,
  hostQueryKey,
} from "@/lib/host-api";
import type { HostRef } from "@/lib/host-ref";
import type { AptChangelogGroup } from "@/types/api";
import type { AptHistoryEntry } from "../types/apt-history";

type AptChangelogEntry = AptChangelogGroup["entries"][number];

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

/** The query naming a transaction: start_time, and start_index when it is not 0. */
function transactionQuery(entry: AptHistoryEntry): URLSearchParams {
  const q = new URLSearchParams({ start_time: String(entry["start-time"]) });
  if (entry["start-index"] !== 0) {
    q.set("start_index", String(entry["start-index"]));
  }
  return q;
}

/** The changelogs of one transaction's packages, by source package, read while `enabled`. */
export function useTransactionChangelogs(
  host: HostRef,
  entry: AptHistoryEntry,
  enabled: boolean,
) {
  const query = transactionQuery(entry);
  return useQuery({
    queryKey: aptKey(host, "changelogs", query.toString()),
    queryFn: () =>
      apiClient.list<AptChangelogGroup>(
        hostAptTransactionPath(host, "transaction-changelogs", query),
      ),
    enabled: enabled && hostNamed(host),
    staleTime: Infinity,
  });
}

/** One transaction's terminal output, styled, read while `enabled`. */
export function useTransactionTermlog(
  host: HostRef,
  entry: AptHistoryEntry,
  enabled: boolean,
) {
  const query = transactionQuery(entry);
  return useQuery({
    queryKey: aptKey(host, "termlog", query.toString()),
    queryFn: () =>
      apiClient.get<{ text: string }>(
        hostAptTransactionPath(host, "termlog", query),
      ),
    enabled: enabled && hostNamed(host),
    // A running transaction is still writing it.
    staleTime: entry.running === true ? 0 : Infinity,
  });
}

/**
 * An installed package's changelog entries, newest first, between the two
 * versions (either may be empty), read while `enabled`.
 */
export function useInstalledChangelog(
  host: HostRef,
  name: string,
  since: string,
  to: string,
  enabled: boolean,
) {
  const query = new URLSearchParams({ name });
  if (since !== "") query.set("since_version", since);
  if (to !== "") query.set("to_version", to);
  return useQuery({
    queryKey: aptKey(host, "installed-changelog", query.toString()),
    queryFn: () =>
      apiClient.list<AptChangelogEntry>(
        hostAptTransactionPath(host, "installed-changelog", query),
      ),
    enabled: enabled && hostNamed(host),
    staleTime: Infinity,
    retry: false,
  });
}
