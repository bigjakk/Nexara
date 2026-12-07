import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { apiClient } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";
import { errorsHandledLocally } from "@/hooks/useSaveOutcome";
import type {
  EsxiSourceRequest,
  ImportMetadataResponse,
  ImportSource,
  ImportSourceContent,
  StartImportRequest,
  URLMetadataResponse,
  VMImportJob,
} from "@/types/api";

// Parse an importable source (OVA/OVF/ESXi guest) into a pre-filled guest definition.
export function useImportMetadata() {
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({
      clusterId,
      node,
      storage,
      volume,
    }: {
      clusterId: string;
      node: string;
      storage: string;
      volume: string;
    }) =>
      apiClient.post<ImportMetadataResponse>(
        apiPath`/api/v1/clusters/${clusterId}/import-metadata`,
        { node, storage, volume },
      ),
  });
}

// List the cluster's import-capable storages + ESXi sources, deduplicated (shared storages
// once, non-shared per node), each paired with an online node to browse it from.
export function useImportSources(clusterId: string) {
  return useQuery({
    queryKey: ["clusters", clusterId, "import-sources"],
    queryFn: () =>
      apiClient.list<ImportSource>(
        apiPath`/api/v1/clusters/${clusterId}/vm-import-sources`,
      ),
    enabled: clusterId.length > 0,
  });
}

// List importable volumes/guests on a storage as seen from a specific (online) node.
export function useImportSourceContent(
  clusterId: string,
  storage: string | null,
  node: string | null,
) {
  return useQuery({
    queryKey: ["clusters", clusterId, "import-content", storage, node],
    queryFn: () => {
      const params = new URLSearchParams({
        storage: storage ?? "",
        node: node ?? "",
      });
      return apiClient.get<ImportSourceContent>(
        apiPath`/api/v1/clusters/${clusterId}/vm-import-sources/content?${params}`,
      );
    },
    enabled: clusterId.length > 0 && !!storage && !!node,
  });
}

// Ask Proxmox to detect a download's filename/size before staging it (the PVE "Query URL").
export function useQueryURLMetadata() {
  return useMutation({
    mutationFn: ({
      clusterId,
      node,
      url,
      verifyCertificates,
    }: {
      clusterId: string;
      node: string;
      url: string;
      /** Omitted, Proxmox verifies the host's certificate. */
      verifyCertificates?: boolean;
    }) => {
      const params = new URLSearchParams({ url });
      if (node) params.set("node", node);
      if (verifyCertificates !== undefined) {
        params.set("verify-certificates", verifyCertificates ? "1" : "0");
      }
      return apiClient.get<URLMetadataResponse>(
        apiPath`/api/v1/clusters/${clusterId}/query-url-metadata?${params}`,
      );
    },
  });
}

export function useStartImport() {
  const queryClient = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({
      clusterId,
      body,
    }: {
      clusterId: string;
      body: StartImportRequest;
    }) =>
      apiClient.post<VMImportJob>(
        apiPath`/api/v1/clusters/${clusterId}/vm-imports`,
        body,
      ),
    onSuccess: (_data, variables) => {
      void queryClient.invalidateQueries({
        queryKey: ["clusters", variables.clusterId, "vm-imports"],
      });
    },
  });
}

export function useImportJobs(clusterId: string) {
  return useQuery({
    queryKey: ["clusters", clusterId, "vm-imports"],
    queryFn: () =>
      apiClient.list<VMImportJob>(
        apiPath`/api/v1/clusters/${clusterId}/vm-imports`,
      ),
    enabled: clusterId.length > 0,
    // Poll only while an import is in flight; stop once every job is terminal
    // (matches the CVE-scan / rolling-update query pattern).
    refetchInterval: (query) =>
      (query.state.data ?? []).some(
        (j) => j.status === "pending" || j.status === "running",
      )
        ? 5000
        : false,
  });
}

export function useCancelImport() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({
      clusterId,
      id,
      deleteVm,
    }: {
      clusterId: string;
      id: string;
      deleteVm: boolean;
    }) =>
      apiClient.post<VMImportJob>(
        apiPath`/api/v1/clusters/${clusterId}/vm-imports/${id}/cancel`,
        { delete_vm: deleteVm },
      ),
    onSuccess: (_data, variables) => {
      void queryClient.invalidateQueries({
        queryKey: ["clusters", variables.clusterId, "vm-imports"],
      });
    },
  });
}

export function useRegisterEsxiSource() {
  const queryClient = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({
      clusterId,
      body,
    }: {
      clusterId: string;
      body: EsxiSourceRequest;
    }) =>
      apiClient.post<{ status: string; storage: string }>(
        apiPath`/api/v1/clusters/${clusterId}/vm-import-sources/esxi`,
        body,
      ),
    onSuccess: (_data, variables) => {
      void queryClient.invalidateQueries({
        queryKey: ["clusters", variables.clusterId, "import-sources"],
      });
      void queryClient.invalidateQueries({
        queryKey: ["clusters", variables.clusterId, "storage"],
      });
    },
  });
}

export function useDeleteImportSource() {
  const queryClient = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({
      clusterId,
      storage,
    }: {
      clusterId: string;
      storage: string;
    }) =>
      apiClient.delete<{ status: string; storage: string }>(
        apiPath`/api/v1/clusters/${clusterId}/vm-import-sources/${storage}`,
      ),
    onSuccess: (_data, variables) => {
      void queryClient.invalidateQueries({
        queryKey: ["clusters", variables.clusterId, "import-sources"],
      });
      void queryClient.invalidateQueries({
        queryKey: ["clusters", variables.clusterId, "storage"],
      });
    },
  });
}

export function useEnableImportContent() {
  const queryClient = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({
      clusterId,
      storage,
    }: {
      clusterId: string;
      storage: string;
    }) =>
      apiClient.post<{ status: string; storage: string; content: string }>(
        apiPath`/api/v1/clusters/${clusterId}/vm-import-sources/enable-content`,
        { storage },
      ),
    onSuccess: (_data, variables) => {
      void queryClient.invalidateQueries({
        queryKey: ["clusters", variables.clusterId, "import-sources"],
      });
      void queryClient.invalidateQueries({
        queryKey: ["clusters", variables.clusterId, "storage"],
      });
    },
  });
}

// --- Import Hard Disk (an import storage's image onto an existing VM) ---

export interface ImportDiskParams {
  clusterId: string;
  vmId: string;
  /** <storage>:import/<file>, as the import storage lists it. */
  source: string;
  targetStorage: string;
  bus: string;
  /** Left out, the server takes the lowest free slot. */
  index?: number | undefined;
  format?: string | undefined;
  /** The new disk's options as a drive string's keys (cache=none,...). */
  options?: string;
}

export function useImportVMDisk() {
  const queryClient = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: (p: ImportDiskParams) =>
      apiClient.post<{ upid: string; status: string }>(
        apiPath`/api/v1/clusters/${p.clusterId}/vms/${p.vmId}/disks/import`,
        {
          source: p.source,
          target_storage: p.targetStorage,
          bus: p.bus,
          ...(p.index !== undefined ? { index: p.index } : {}),
          ...(p.format ? { format: p.format } : {}),
          ...(p.options ? { options: p.options } : {}),
        },
      ),
    onSuccess: (_data, p) => {
      void queryClient.invalidateQueries({
        queryKey: ["clusters", p.clusterId, "vms", p.vmId, "config"],
      });
    },
  });
}
