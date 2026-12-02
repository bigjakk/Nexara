import { useMutation, useQuery } from "@tanstack/react-query";
import { apiClient } from "@/lib/api-client";
import { hostNamed, hostPackagesPath, hostQueryKey } from "@/lib/host-api";
import type { HostRef } from "@/lib/host-ref";
import type { AptPackage, AptPackageVersion } from "@/types/api";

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
