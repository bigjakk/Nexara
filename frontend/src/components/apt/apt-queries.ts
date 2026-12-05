import { useMutation, useQuery } from "@tanstack/react-query";
import { apiClient } from "@/lib/api-client";
import {
  hostChangelogPath,
  hostNamed,
  hostPackagesPath,
  hostQueryKey,
} from "@/lib/host-api";
import type { HostRef } from "@/lib/host-ref";
import type {
  AptChangelogGroup,
  AptPackage,
  AptPackageVersion,
} from "@/types/api";

/**
 * The query key of a host's package reads. A node's keeps the key it had,
 * ["node-packages", cluster, node, …], which the rolling-update screens
 * invalidate; a PBS server's sits under its host key.
 */
export function packagesKey(host: HostRef, ...rest: readonly unknown[]) {
  return host.kind === "pve-node"
    ? ["node-packages", host.clusterId, host.node, ...rest]
    : hostQueryKey(host, "packages", ...rest);
}

/** The updates pending on a host: apt's list, read live. */
export function usePackages(host: HostRef) {
  return useQuery({
    queryKey: packagesKey(host),
    queryFn: () => apiClient.list<AptPackage>(hostPackagesPath(host, "")),
    enabled: hostNamed(host),
  });
}

/** Proxmox's Refresh: apt-get update on the host, a task. */
export function useRefreshPackages(host: HostRef) {
  return useMutation({
    mutationFn: () =>
      apiClient.post<{ status: string; upid: string }>(
        hostPackagesPath(host, "refresh"),
      ),
  });
}

/** Proxmox's Package versions of the host, read while `enabled`. */
export function usePackageVersions(host: HostRef, enabled: boolean) {
  return useQuery({
    queryKey: packagesKey(host, "versions"),
    queryFn: () =>
      apiClient.list<AptPackageVersion>(hostPackagesPath(host, "versions")),
    enabled,
  });
}

/** A pending package's changelog, read while `pkg` is set. */
export function usePackageChangelog(host: HostRef, pkg: AptPackage | null) {
  const query = new URLSearchParams({
    name: pkg?.Package ?? "",
    version: pkg?.Version ?? "",
  });
  return useQuery({
    queryKey: packagesKey(host, "changelog", query.toString()),
    queryFn: () =>
      apiClient.get<{ changelog: string }>(hostChangelogPath(host, query)),
    enabled: pkg !== null,
    staleTime: Infinity,
  });
}

/** What All changelogs answers: the groups, and whether the host has the call. */
export interface UpdateChangelogs {
  groups: AptChangelogGroup[];
  offered: boolean;
}

/**
 * Proxmox's All changelogs of the host (pve-manager 9.2.31, a PBS from
 * apt/update-changelogs), read while `enabled`. A PBS server without the call
 * answers offered false rather than failing.
 */
export function useUpdateChangelogs(host: HostRef, enabled: boolean) {
  return useQuery({
    queryKey: packagesKey(host, "changelogs"),
    queryFn: async (): Promise<UpdateChangelogs> => {
      if (host.kind === "pve-node") {
        return {
          groups: await apiClient.list<AptChangelogGroup>(
            hostPackagesPath(host, "changelogs"),
          ),
          offered: true,
        };
      }
      const answer = await apiClient.get<{
        items: AptChangelogGroup[];
        offered: boolean;
      }>(hostPackagesPath(host, "changelogs"));
      return { groups: answer.items, offered: answer.offered };
    },
    enabled,
  });
}
