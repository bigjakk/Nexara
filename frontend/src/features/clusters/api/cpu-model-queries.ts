import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { apiClient } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";
import { errorsHandledLocally } from "@/hooks/useSaveOutcome";
import type { CPUFlagResponse } from "./cluster-queries";
import type { CustomCPUModel } from "../lib/cpu-model-form";

const modelsKey = (clusterId: string) =>
  ["clusters", clusterId, "custom-cpu-models"] as const;

/** `enabled` is false for a cluster Proxmox's feature is known to be missing from. */
export function useCustomCPUModels(clusterId: string, enabled = true) {
  return useQuery({
    queryKey: modelsKey(clusterId),
    queryFn: () =>
      apiClient.list<CustomCPUModel>(
        apiPath`/api/v1/clusters/${clusterId}/qemu/custom-cpu-models`,
      ),
    enabled: enabled && clusterId.length > 0,
  });
}

/** Every flag QEMU understands, which a custom model may name. */
export function useClusterCPUFlags(clusterId: string, enabled = true) {
  return useQuery({
    queryKey: ["clusters", clusterId, "qemu-cpu-flags"],
    queryFn: () =>
      apiClient.list<CPUFlagResponse>(
        apiPath`/api/v1/clusters/${clusterId}/qemu/cpu-flags`,
      ),
    enabled: enabled && clusterId.length > 0,
    staleTime: 300_000,
  });
}

// The dialog shows a failure itself and settles each save through useSaveOutcome.
export function useCreateCustomCPUModel(clusterId: string) {
  const qc = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: (body: Record<string, unknown>) =>
      apiClient.post(
        apiPath`/api/v1/clusters/${clusterId}/qemu/custom-cpu-models`,
        body,
      ),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: modelsKey(clusterId) });
    },
  });
}

export function useUpdateCustomCPUModel(clusterId: string) {
  const qc = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({
      cputype,
      body,
    }: {
      cputype: string;
      body: Record<string, unknown>;
    }) =>
      apiClient.put(
        apiPath`/api/v1/clusters/${clusterId}/qemu/custom-cpu-models/${cputype}`,
        body,
      ),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: modelsKey(clusterId) });
    },
  });
}

/** A failure is the app's toast: a row has nothing open to show it in. */
export function useDeleteCustomCPUModel(clusterId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (cputype: string) =>
      apiClient.delete(
        apiPath`/api/v1/clusters/${clusterId}/qemu/custom-cpu-models/${cputype}`,
      ),
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: modelsKey(clusterId) });
    },
  });
}
