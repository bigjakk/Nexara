import {
  type QueryClient,
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";
import { apiClient, openApiRequest, type ListResponse } from "@/lib/api-client";
import { apiPath, queryParams } from "@/lib/api-path";
import { errorsHandledLocally } from "@/hooks/useSaveOutcome";
import { signedInUserID, usePBSKeyStore } from "@/stores/pbs-key-store";
import type { ClusterResponse, StorageResponse } from "@/types/api";
import type {
  StorageContentItem,
  StorageActionResponse,
  StorageConfigResponse,
  CreateStorageRequest,
  UpdateStorageRequest,
  StorageWriteResponse,
  OCIPullRequest,
  DownloadURLRequest,
  DownloadApplianceRequest,
  ApplianceTemplate,
  ISCSITarget,
  NodeStorage,
  ScanKind,
  ScanOption,
  StoragePlugin,
} from "../types/storage";
import { useRefreshInterval } from "@/lib/refresh-interval";

// --- Storage pools for a cluster ---

export function useClusterStorage(clusterId: string) {
  const refetchInterval = useRefreshInterval(60_000);
  return useQuery({
    queryKey: ["clusters", clusterId, "storage"],
    queryFn: () =>
      apiClient.list<StorageResponse>(
        apiPath`/api/v1/clusters/${clusterId}/storage`,
      ),
    enabled: clusterId.length > 0,
    staleTime: 30_000,
    refetchInterval,
  });
}

// --- Storage content listing ---

export function useStorageContent(clusterId: string, storageId: string) {
  return useQuery({
    queryKey: ["clusters", clusterId, "storage", storageId, "content"],
    queryFn: () =>
      apiClient.list<StorageContentItem>(
        apiPath`/api/v1/clusters/${clusterId}/storage/${storageId}/content`,
      ),
    enabled: clusterId.length > 0 && storageId.length > 0,
  });
}

// --- Upload file with progress ---

/**
 * Proxmox's checksum-algorithm enum, the same for an upload and a download
 * from URL (pve-storage API2/Storage/Status.pm).
 */
export const CHECKSUM_ALGORITHMS = [
  { value: "md5", label: "MD5" },
  { value: "sha1", label: "SHA-1" },
  { value: "sha224", label: "SHA-224" },
  { value: "sha256", label: "SHA-256" },
  { value: "sha384", label: "SHA-384" },
  { value: "sha512", label: "SHA-512" },
] as const;

export type ChecksumAlgorithm = (typeof CHECKSUM_ALGORITHMS)[number]["value"];

interface UploadParams {
  clusterId: string;
  storageId: string;
  content: "iso" | "vztmpl" | "import";
  file: File;
  /** Proxmox's task checks the file against it; both or neither. */
  checksumAlgorithm?: ChecksumAlgorithm | undefined;
  checksum?: string | undefined;
  onProgress?: (percent: number) => void;
}

/**
 * The upload's body, in the order the server reads it: content, filesize,
 * checksum-algorithm and checksum, then the file. A field after the file is
 * never read.
 */
export function uploadForm({
  content,
  file,
  checksumAlgorithm,
  checksum,
}: Pick<
  UploadParams,
  "content" | "file" | "checksumAlgorithm" | "checksum"
>): FormData {
  const formData = new FormData();
  formData.append("content", content);
  formData.append("filesize", String(file.size));
  if (checksumAlgorithm && checksum) {
    formData.append("checksum-algorithm", checksumAlgorithm);
    formData.append("checksum", checksum);
  }
  formData.append("file", file);
  return formData;
}

async function uploadFile({
  clusterId,
  storageId,
  onProgress,
  ...form
}: UploadParams): Promise<StorageActionResponse> {
  // openApiRequest checks the path, opens the request and sets its
  // Authorization header from a fresh access token — an XHR's must be set
  // before send(), and it is too late to refresh once a 401 lands.
  const xhr = await openApiRequest(
    "POST",
    apiPath`/api/v1/clusters/${clusterId}/storage/${storageId}/upload`,
  );
  return new Promise((resolve, reject) => {
    xhr.withCredentials = true;

    xhr.upload.addEventListener("progress", (e) => {
      if (e.lengthComputable && onProgress) {
        onProgress(Math.round((e.loaded / e.total) * 100));
      }
    });

    xhr.addEventListener("load", () => {
      if (xhr.status >= 200 && xhr.status < 300) {
        try {
          resolve(JSON.parse(xhr.responseText) as StorageActionResponse);
        } catch {
          resolve({ upid: "", status: "completed" });
        }
      } else {
        try {
          const err = JSON.parse(xhr.responseText) as { message?: string };
          reject(
            new Error(err.message ?? `Upload failed (${String(xhr.status)})`),
          );
        } catch {
          reject(new Error(`Upload failed (${String(xhr.status)})`));
        }
      }
    });

    xhr.addEventListener("error", () => {
      reject(new Error("Network error during upload"));
    });

    xhr.addEventListener("abort", () => {
      reject(new Error("Upload aborted"));
    });

    xhr.send(uploadForm(form));
  });
}

export function useUploadFile() {
  const queryClient = useQueryClient();

  return useMutation({
    ...errorsHandledLocally,
    mutationFn: (params: UploadParams) => uploadFile(params),
    onSuccess: (_data, variables) => {
      void queryClient.invalidateQueries({
        queryKey: [
          "clusters",
          variables.clusterId,
          "storage",
          variables.storageId,
          "content",
        ],
      });
    },
  });
}

// --- Delete content ---

interface DeleteContentParams {
  clusterId: string;
  storageId: string;
  volume: string;
}

export function useDeleteContent() {
  const queryClient = useQueryClient();

  return useMutation({
    mutationFn: ({ clusterId, storageId, volume }: DeleteContentParams) =>
      apiClient.delete<StorageActionResponse>(
        apiPath`/api/v1/clusters/${clusterId}/storage/${storageId}/content/${volume}`,
      ),
    onSuccess: (_data, variables) => {
      void queryClient.invalidateQueries({
        queryKey: [
          "clusters",
          variables.clusterId,
          "storage",
          variables.storageId,
          "content",
        ],
      });
    },
  });
}

// --- Storage config (for editing) ---

export function useStorageConfig(clusterId: string, storageId: string) {
  return useQuery({
    queryKey: ["clusters", clusterId, "storage", storageId, "config"],
    queryFn: () =>
      apiClient.get<StorageConfigResponse>(
        apiPath`/api/v1/clusters/${clusterId}/storage/${storageId}/config`,
      ),
    enabled: clusterId.length > 0 && storageId.length > 0,
    // The dialog pins the digest of what it read, so it reads fresh each open.
    staleTime: 0,
  });
}

// --- Storage plugins ---

/**
 * The storage plugins of the cluster's API node, with their schemas (Proxmox VE
 * 9.2.29 or later; an older node answers none). A schema names the sensitive
 * settings and holds no value of any storage, so this is an ordinary cached read.
 */
export function useStoragePlugins(
  clusterId: string,
  origin: "builtin" | "custom",
  enabled = true,
) {
  return useQuery({
    queryKey: ["clusters", clusterId, "storage-plugins", origin],
    queryFn: () =>
      apiClient.list<StoragePlugin>(
        apiPath`/api/v1/clusters/${clusterId}/plugins/storage?${new URLSearchParams({ origin })}`,
      ),
    enabled: enabled && clusterId.length > 0,
    staleTime: 5 * 60_000,
  });
}

// --- Create storage ---

interface CreateStorageParams {
  clusterId: string;
  data: CreateStorageRequest;
}

// Both storage writes can carry a PBS encryption key: a pasted one in their
// variables, a generated one in their data. gcTime 0 drops the finished
// mutation from TanStack's cache as soon as nothing observes it, rather than
// the default five minutes later — the dialogs reset theirs once the save
// completes, by which time any generated key is in usePBSKeyStore.
const STORAGE_WRITE_GC_TIME = 0;

interface WriteFiling {
  owner: string | undefined;
  clusterName: string | null;
}

/**
 * What a storage write's key would be filed under, taken by the hooks'
 * onMutate before the request goes out: the user signed in then, whom alone
 * a generated key is shown to (usePBSKeyStore) — by the time the answer comes
 * the session may have ended or passed to someone else — and the name of the
 * cluster the storage is on, from the cluster list AppShell already keeps
 * loaded, so the must-save dialog can say which cluster the key is for.
 */
function writeFiling(queryClient: QueryClient, clusterId: string): WriteFiling {
  const clusters = queryClient.getQueryData<ClusterResponse[]>(["clusters"]);
  return {
    owner: signedInUserID(),
    clusterName: clusters?.find((c) => c.id === clusterId)?.name ?? null,
  };
}

/**
 * Hands a key Proxmox generated for this write to the must-save dialog.
 *
 * Whether one was generated is decided from what was sent — encryption-key
 * "autogen" — never from the response: a pasted key must not open the dialog,
 * even from a response that echoed it. The API drops that echo already
 * (proxmox.storageWriteResult); this is the second line.
 *
 * A write sent with no one signed in has no one to show a key to, so it is
 * not queued at all. The storage dialogs are reachable only signed in; this
 * only keeps such a key from being shown to whoever signs in next.
 *
 * Called from the hooks' own onSuccess, not from the caller's per-call one.
 * TanStack runs a hook's callbacks from the mutation itself, so the key is
 * delivered even when the dialog that started the save closed, or the page
 * changed, before the answer came; a per-call callback reaches only an observer
 * that is still there.
 */
function deliverGeneratedKey(
  sent: Record<string, string>,
  response: StorageWriteResponse,
  cluster: string,
  { owner, clusterName }: WriteFiling,
) {
  if (sent["encryption-key"] !== "autogen") return;
  if (owner === undefined) return;
  usePBSKeyStore.getState().deliver({
    owner,
    cluster,
    clusterName,
    storage: response.storage,
    keyText: response.generated_encryption_key ?? "",
  });
}

export function useCreateStorage() {
  const queryClient = useQueryClient();

  return useMutation({
    ...errorsHandledLocally,
    gcTime: STORAGE_WRITE_GC_TIME,
    mutationFn: ({ clusterId, data }: CreateStorageParams) =>
      apiClient.post<StorageWriteResponse>(
        apiPath`/api/v1/clusters/${clusterId}/storage`,
        data,
      ),
    onMutate: (variables) => writeFiling(queryClient, variables.clusterId),
    onSuccess: (response, variables, filing) => {
      deliverGeneratedKey(
        variables.data.params,
        response,
        variables.clusterId,
        filing,
      );
      void queryClient.invalidateQueries({
        queryKey: ["clusters", variables.clusterId, "storage"],
      });
    },
  });
}

// --- Update storage ---

interface UpdateStorageParams {
  clusterId: string;
  storageId: string;
  data: UpdateStorageRequest;
}

export function useUpdateStorage() {
  const queryClient = useQueryClient();

  return useMutation({
    ...errorsHandledLocally,
    gcTime: STORAGE_WRITE_GC_TIME,
    mutationFn: ({ clusterId, storageId, data }: UpdateStorageParams) =>
      apiClient.put<StorageWriteResponse>(
        apiPath`/api/v1/clusters/${clusterId}/storage/${storageId}`,
        data,
      ),
    onMutate: (variables) => writeFiling(queryClient, variables.clusterId),
    onSuccess: (response, variables, filing) => {
      deliverGeneratedKey(
        variables.data.params,
        response,
        variables.clusterId,
        filing,
      );
      void queryClient.invalidateQueries({
        queryKey: ["clusters", variables.clusterId, "storage"],
      });
    },
  });
}

// --- Pull OCI image ---

interface PullOCIParams {
  clusterId: string;
  storageId: string;
  data: OCIPullRequest;
}

export function usePullOCIImage() {
  const queryClient = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({ clusterId, storageId, data }: PullOCIParams) =>
      apiClient.post<StorageActionResponse>(
        apiPath`/api/v1/clusters/${clusterId}/storage/${storageId}/oci-pull`,
        data,
      ),
    onSuccess: (_data, variables) => {
      void queryClient.invalidateQueries({
        queryKey: [
          "clusters",
          variables.clusterId,
          "storage",
          variables.storageId,
          "content",
        ],
      });
    },
  });
}

export interface StorageIdentity {
  id: string;
  type: string;
  /** The registered PBS server this PBS storage is, when the caller may view it. */
  pbs_server_id?: string;
}

/** What a PBS storage is, by Proxmox's instance id; a node without the route answers 501 and nothing shows. */
export function useStorageIdentity(
  clusterId: string,
  storageId: string,
  enabled: boolean,
) {
  return useQuery({
    // Outside the ["clusters", ...] prefixes an inventory change refetches.
    queryKey: ["storage-identity", clusterId, storageId],
    queryFn: () =>
      apiClient.get<StorageIdentity>(
        apiPath`/api/v1/clusters/${clusterId}/storage/${storageId}/identity`,
      ),
    enabled,
    retry: false,
    staleTime: 5 * 60_000,
  });
}

/** The tags of an OCI repository, asked of the pool's node (skopeo) on demand. */
export function useOCITags() {
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({
      clusterId,
      storageId,
      reference,
    }: {
      clusterId: string;
      storageId: string;
      reference: string;
    }) =>
      apiClient.list<string>(
        apiPath`/api/v1/clusters/${clusterId}/storage/${storageId}/oci-tags?${queryParams({ reference })}`,
      ),
  });
}

// --- Download URL to storage ---

interface DownloadURLParams {
  clusterId: string;
  storageId: string;
  data: DownloadURLRequest;
}

export function useDownloadURL() {
  const queryClient = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({ clusterId, storageId, data }: DownloadURLParams) =>
      apiClient.post<StorageActionResponse>(
        apiPath`/api/v1/clusters/${clusterId}/storage/${storageId}/download-url`,
        data,
      ),
    onSuccess: (_data, variables) => {
      void queryClient.invalidateQueries({
        queryKey: [
          "clusters",
          variables.clusterId,
          "storage",
          variables.storageId,
          "content",
        ],
      });
    },
  });
}

// --- Appliance catalog ---

/**
 * Proxmox's appliance catalogue as the storage's node has it, the node a
 * download into the storage runs on: each node keeps its own (pveam update).
 */
export function useAppliances(
  clusterId: string,
  storageId: string,
  enabled = true,
) {
  return useQuery({
    queryKey: ["clusters", clusterId, "appliances", storageId],
    queryFn: () =>
      apiClient.list<ApplianceTemplate>(
        apiPath`/api/v1/clusters/${clusterId}/storage/${storageId}/appliances`,
      ),
    enabled: enabled && clusterId.length > 0 && storageId.length > 0,
    staleTime: 60 * 60 * 1000,
    gcTime: 24 * 60 * 60 * 1000,
  });
}

// --- Download appliance ---

interface DownloadApplianceParams {
  clusterId: string;
  storageId: string;
  data: DownloadApplianceRequest;
}

export function useDownloadAppliance() {
  const queryClient = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({ clusterId, storageId, data }: DownloadApplianceParams) =>
      apiClient.post<StorageActionResponse>(
        apiPath`/api/v1/clusters/${clusterId}/storage/${storageId}/appliances`,
        data,
      ),
    onSuccess: (_data, variables) => {
      void queryClient.invalidateQueries({
        queryKey: [
          "clusters",
          variables.clusterId,
          "storage",
          variables.storageId,
          "content",
        ],
      });
    },
  });
}

// --- Delete storage ---

interface DeleteStorageParams {
  clusterId: string;
  storageId: string;
}

export function useDeleteStorage() {
  const queryClient = useQueryClient();

  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({ clusterId, storageId }: DeleteStorageParams) =>
      apiClient.delete<{ status: string; storage: string }>(
        apiPath`/api/v1/clusters/${clusterId}/storage/${storageId}`,
      ),
    onSuccess: (_data, variables) => {
      void queryClient.invalidateQueries({
        queryKey: ["clusters", variables.clusterId, "storage"],
      });
    },
  });
}

// --- iSCSI target discovery ---

/**
 * Discovers the target IQNs advertised by an iSCSI portal, so the storage
 * dialogs can offer them instead of making the operator type one.
 *
 * The scan makes a Proxmox node open an outbound connection to the portal, so
 * the endpoint requires manage:storage and the query stays disabled until the
 * caller passes a portal worth probing. Failures are surfaced, not retried —
 * an unreachable portal should fall back to manual entry immediately.
 */
export function useISCSITargets(clusterId: string, portal: string) {
  const trimmed = portal.trim();
  return useQuery({
    queryKey: ["clusters", clusterId, "scan", "iscsi", trimmed],
    queryFn: () =>
      apiClient.list<ISCSITarget>(
        apiPath`/api/v1/clusters/${clusterId}/scan/iscsi?portal=${trimmed}`,
      ),
    enabled: clusterId.length > 0 && trimmed.length > 0,
    retry: false,
    staleTime: 30_000,
  });
}

/** The form fields that name a scan's target, per kind; the password is never one. */
export const SCAN_TARGET_FIELDS: Record<ScanKind, readonly string[]> = {
  nfs: ["server"],
  cifs: ["server", "username", "domain"],
  lvm: [],
  lvmthin: ["vgname"],
  zfs: [],
};

/** Rows of each scan's answer, as {value, detail}. */
const SCAN_ROWS: Record<ScanKind, (row: Record<string, string>) => ScanOption> =
  {
    nfs: (r) => ({ value: r["path"] ?? "", detail: r["options"] ?? "" }),
    cifs: (r) => ({ value: r["share"] ?? "", detail: r["description"] ?? "" }),
    lvm: (r) => ({ value: r["vg"] ?? "", detail: "" }),
    lvmthin: (r) => ({ value: r["lv"] ?? "", detail: "" }),
    zfs: (r) => ({ value: r["pool"] ?? "", detail: "" }),
  };

/**
 * What Add storage's pickers discover (GET/POST .../scan/<kind>): a server's NFS
 * exports and CIFS shares, a node's volume groups,
 * thin pools and ZFS pools. `params` are the form's values, `node` the node that
 * scans; the target is what the user typed (the node dials it), so nothing stored
 * is sent.
 *
 * CIFS sends a password, in a POST body. It is not in the query key
 * (the key is what the cache and devtools show), the entry is dropped the moment
 * nothing observes it (`gcTime: 0`), and a failed scan is never retried: a
 * second attempt is a second login. It runs only when the caller refetches (a click).
 */
export function useStorageScan(
  clusterId: string,
  kind: ScanKind,
  params: Record<string, string>,
  node: string,
  enabled: boolean,
  manual: boolean,
) {
  const target = SCAN_TARGET_FIELDS[kind].map((k) => (params[k] ?? "").trim());
  return useQuery({
    queryKey: ["clusters", clusterId, "scan", kind, node, ...target],
    queryFn: async () => {
      const field = (k: string) => (params[k] ?? "").trim();
      let rows: Record<string, string>[];
      if (kind === "cifs") {
        const body: Record<string, string> = {
          server: field("server"),
          node,
        };
        for (const k of ["username", "domain"]) {
          if (field(k) !== "") body[k] = field(k);
        }
        // Not trimmed: a password may begin or end with a space.
        const password = params["password"] ?? "";
        if (password !== "") body["password"] = password;
        const path = apiPath`/api/v1/clusters/${clusterId}/scan/cifs`;
        rows = (
          await apiClient.post<ListResponse<Record<string, string>>>(path, body)
        ).items;
      } else {
        const q = queryParams({
          node,
          server: kind === "nfs" ? field("server") : undefined,
          vg: kind === "lvmthin" ? field("vgname") : undefined,
        });
        const path =
          kind === "nfs"
            ? apiPath`/api/v1/clusters/${clusterId}/scan/nfs?${q}`
            : kind === "lvm"
              ? apiPath`/api/v1/clusters/${clusterId}/scan/lvm?${q}`
              : kind === "lvmthin"
                ? apiPath`/api/v1/clusters/${clusterId}/scan/lvmthin?${q}`
                : apiPath`/api/v1/clusters/${clusterId}/scan/zfs?${q}`;
        rows = await apiClient.list<Record<string, string>>(path);
      }
      return rows.map(SCAN_ROWS[kind]).filter((o) => o.value !== "");
    },
    // A manual scan (it sends a password) runs on refetch() only: not on mount,
    // and not again on a reconnect or a refocus, each of which would be a second login.
    enabled: clusterId.length > 0 && enabled && !manual,
    refetchOnReconnect: !manual,
    refetchOnWindowFocus: !manual,
    retry: false,
    staleTime: 0,
    gcTime: 0,
  });
}

/**
 * The storages a node sees that take content, with the formats a new volume on
 * each may take (GET .../nodes/:node_name/storage?format=1), as Proxmox's disk
 * storage selector reads them.
 */
export function useNodeStorageFormats(
  clusterId: string,
  nodeName: string,
  content: string,
  enabled = true,
) {
  return useQuery({
    queryKey: [
      "clusters",
      clusterId,
      "nodes",
      nodeName,
      "storage-formats",
      content,
    ],
    queryFn: () =>
      apiClient.list<NodeStorage>(
        apiPath`/api/v1/clusters/${clusterId}/nodes/${nodeName}/storage?${new URLSearchParams({ content, format: "1" })}`,
      ),
    enabled: enabled && clusterId.length > 0 && nodeName.length > 0,
  });
}
