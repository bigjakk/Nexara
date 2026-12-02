import { useQuery, useMutation, useQueryClient } from "@tanstack/react-query";
import { apiClient } from "@/lib/api-client";
import {
  hostAptRepositoriesPath,
  hostNamed,
  hostQueryKey,
} from "@/lib/host-api";
import type { HostRef } from "@/lib/host-ref";
import type { AptRepositoryResponse } from "@/types/api";

// Proxmox VE's and PBS's own APIs agree: PUT adds a standard repository and
// POST changes an entry. Nexara's PVE node routes are the reversed ones (PUT
// enables or disables, POST adds); its PBS routes follow PBS.

export function useAptRepositories(
  host: HostRef,
  options?: { refetchInterval?: number | false },
) {
  return useQuery({
    queryKey: hostQueryKey(host, "apt-repositories"),
    queryFn: () =>
      apiClient.get<AptRepositoryResponse>(hostAptRepositoriesPath(host)),
    enabled: hostNamed(host),
    ...options,
  });
}

export function useToggleAptRepository(host: HostRef) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (data: {
      path: string;
      index: number;
      enabled: boolean;
      digest: string;
    }) =>
      host.kind === "pve-node"
        ? apiClient.put<{ status: string }>(hostAptRepositoriesPath(host), data)
        : apiClient.post<{ status: string }>(
            hostAptRepositoriesPath(host),
            data,
          ),
    onSuccess: () => {
      void qc.invalidateQueries({
        queryKey: hostQueryKey(host, "apt-repositories"),
      });
    },
  });
}

export function useAddStandardAptRepository(host: HostRef) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (data: { handle: string; digest: string }) =>
      host.kind === "pve-node"
        ? apiClient.post<{ status: string }>(
            hostAptRepositoriesPath(host),
            data,
          )
        : apiClient.put<{ status: string }>(
            hostAptRepositoriesPath(host),
            data,
          ),
    onSuccess: () => {
      void qc.invalidateQueries({
        queryKey: hostQueryKey(host, "apt-repositories"),
      });
    },
  });
}
