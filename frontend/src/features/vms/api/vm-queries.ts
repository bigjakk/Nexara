import { useState } from "react";
import {
  useMutation,
  useQuery,
  useQueryClient,
  type QueryClient,
  type UseQueryResult,
} from "@tanstack/react-query";
import { apiClient } from "@/lib/api-client";
import { apiPath, queryParams } from "@/lib/api-path";
import { errorsHandledLocally } from "@/hooks/useSaveOutcome";
import type { VMResponse } from "@/types/api";
import type {
  VMAction,
  VMActionOptions,
  VMActionResponse,
  CloneRequest,
  MigrateRequest,
  ResourceKind,
  Snapshot,
  SnapshotRequest,
  CreateVMRequest,
  CreateCTRequest,
  VMConfig,
} from "../types/vm";
import { anyRunInFlight, type InFlightSightings } from "../lib/schedule-status";
import {
  containerRevertFields,
  type PendingConfigRow,
} from "../lib/pending-config";
import { useRefreshInterval } from "@/lib/refresh-interval";

// --- Shared invalidation helper ---
// Every mutation that changes VM/CT inventory (create, clone, destroy, migrate,
// convert-to-template, rename, pool assignment, etc.) should call this so we
// stop playing whack-a-mole with individual query keys.

function invalidateResourceLists(qc: QueryClient, clusterId: string): void {
  void qc.invalidateQueries({ queryKey: ["clusters", clusterId, "vms"] });
  void qc.invalidateQueries({
    queryKey: ["clusters", clusterId, "containers"],
  });
  void qc.invalidateQueries({ queryKey: ["clusters", clusterId, "vmids"] });
}

// --- All VMIDs in a cluster (for next-available-ID calculation) ---

export function useClusterVMIDs(clusterId: string) {
  return useQuery({
    queryKey: ["clusters", clusterId, "vmids"],
    queryFn: async () => {
      const vms = await apiClient.list<VMResponse>(
        apiPath`/api/v1/clusters/${clusterId}/vms`,
      );
      return new Set(vms.map((vm) => vm.vmid));
    },
    enabled: clusterId.length > 0,
    staleTime: 10_000, // refetch after 10s so deleted VMs are cleared quickly
  });
}

/** The lowest VMID from 100 up that no guest in `used` has. */
export function lowestUnusedVMID(used: ReadonlySet<number>): number {
  let candidate = 100;
  while (used.has(candidate)) candidate++;
  return candidate;
}

/**
 * The VMID a dialog that makes a guest fills in. Proxmox's own suggestion
 * (GET /cluster/nextid) follows the cluster's Next Free Guest ID range and,
 * on Proxmox VE 9.3, its Unique setting, which never offers an ID that was
 * used before; the inventory knows neither. If Proxmox cannot be asked, the
 * lowest unused ID from 100 up stands in.
 *
 * Asked afresh each time `open` turns true, and undefined until that answer
 * (or the stand-in) is in, so a field is never filled with a stale ID.
 */
export function useSuggestedVMID(
  clusterId: string,
  open: boolean,
  usedVMIDs: ReadonlySet<number> | undefined,
): number | undefined {
  const query = useQuery({
    queryKey: ["clusters", clusterId, "next-vmid"],
    queryFn: () =>
      apiClient.get<{ vmid?: unknown }>(
        apiPath`/api/v1/clusters/${clusterId}/next-vmid`,
      ),
    enabled: open && clusterId.length > 0,
    staleTime: 0,
    gcTime: 0,
    retry: false,
  });
  // Not while asking, nor while a paused ask (offline) holds the last answer.
  if (!open || query.fetchStatus !== "idle") return undefined;
  // A failed refetch keeps the last answer as data, so only a success counts.
  const vmid = query.isSuccess ? query.data.vmid : undefined;
  if (typeof vmid === "number" && Number.isInteger(vmid) && vmid > 0) {
    return vmid;
  }
  return usedVMIDs ? lowestUnusedVMID(usedVMIDs) : undefined;
}

// --- Resource pools in a cluster ---

export interface ResourcePool {
  poolid: string;
  comment?: string;
}

export function useResourcePools(clusterId: string) {
  return useQuery({
    queryKey: ["clusters", clusterId, "pools"],
    queryFn: () =>
      apiClient.list<ResourcePool>(
        apiPath`/api/v1/clusters/${clusterId}/pools`,
      ),
    enabled: clusterId.length > 0,
    staleTime: 60_000,
  });
}

// --- Single VM/CT fetch ---

// The path is built inside queryFn, which runs only once `enabled` holds:
// apiPath refuses an empty id, and building it in the hook body would throw
// during render while the id is still loading.
export function useVM(clusterId: string, vmId: string, kind: ResourceKind) {
  const refetchInterval = useRefreshInterval(60_000);
  return useQuery({
    queryKey: [
      "clusters",
      clusterId,
      kind === "ct" ? "containers" : "vms",
      vmId,
    ],
    queryFn: () =>
      apiClient.get<VMResponse>(
        kind === "ct"
          ? apiPath`/api/v1/clusters/${clusterId}/containers/${vmId}`
          : apiPath`/api/v1/clusters/${clusterId}/vms/${vmId}`,
      ),
    enabled: clusterId.length > 0 && vmId.length > 0,
    refetchInterval, // WS events handle immediate updates
  });
}

// --- Lifecycle action (start/stop/shutdown/reboot/reset/suspend/resume) ---

interface ActionParams {
  clusterId: string;
  resourceId: string;
  kind: ResourceKind;
  action: VMAction;
  options?: VMActionOptions | undefined;
}

export function useVMAction() {
  return useMutation({
    mutationFn: ({
      clusterId,
      resourceId,
      kind,
      action,
      options,
    }: ActionParams) => {
      const base =
        kind === "ct"
          ? apiPath`/api/v1/clusters/${clusterId}/containers/${resourceId}/status`
          : apiPath`/api/v1/clusters/${clusterId}/vms/${resourceId}/status`;
      return apiClient.post<VMActionResponse>(base, { action, ...options });
    },
    // No onSuccess invalidation here — the backend publishes a vm_state_change
    // event when the Proxmox task completes and the DB is updated, which
    // triggers invalidation via useEventInvalidation with the correct status.
  });
}

// --- Clone ---

interface CloneParams {
  clusterId: string;
  resourceId: string;
  kind: ResourceKind;
  body: CloneRequest;
}

export function useCloneVM() {
  const queryClient = useQueryClient();

  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({ clusterId, resourceId, kind, body }: CloneParams) => {
      const base =
        kind === "ct"
          ? apiPath`/api/v1/clusters/${clusterId}/containers/${resourceId}/clone`
          : apiPath`/api/v1/clusters/${clusterId}/vms/${resourceId}/clone`;
      return apiClient.post<VMActionResponse>(base, body);
    },
    onSuccess: (_data, variables) => {
      invalidateResourceLists(queryClient, variables.clusterId);
    },
  });
}

// --- Clone to Template ---

interface CloneToTemplateParams {
  clusterId: string;
  resourceId: string;
  kind: ResourceKind;
  body: CloneRequest;
}

export function useCloneToTemplate() {
  const queryClient = useQueryClient();

  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({
      clusterId,
      resourceId,
      kind,
      body,
    }: CloneToTemplateParams) => {
      const base =
        kind === "ct"
          ? apiPath`/api/v1/clusters/${clusterId}/containers/${resourceId}/clone-to-template`
          : apiPath`/api/v1/clusters/${clusterId}/vms/${resourceId}/clone-to-template`;
      return apiClient.post<VMActionResponse>(base, body);
    },
    onSuccess: (_data, variables) => {
      invalidateResourceLists(queryClient, variables.clusterId);
    },
  });
}

// --- Convert to Template ---

interface ConvertToTemplateParams {
  clusterId: string;
  resourceId: string;
  kind: ResourceKind;
}

export function useConvertToTemplate() {
  const queryClient = useQueryClient();

  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({ clusterId, resourceId, kind }: ConvertToTemplateParams) => {
      const base =
        kind === "ct"
          ? apiPath`/api/v1/clusters/${clusterId}/containers/${resourceId}/convert-to-template`
          : apiPath`/api/v1/clusters/${clusterId}/vms/${resourceId}/convert-to-template`;
      return apiClient.post<VMActionResponse>(base, {});
    },
    onSuccess: (_data, variables) => {
      invalidateResourceLists(queryClient, variables.clusterId);
    },
  });
}

// --- Migrate ---

interface MigrateParams {
  clusterId: string;
  containerId: string;
  body: MigrateRequest;
}

export function useMigrateContainer() {
  const queryClient = useQueryClient();

  return useMutation({
    mutationFn: ({ clusterId, containerId, body }: MigrateParams) =>
      apiClient.post<VMActionResponse>(
        apiPath`/api/v1/clusters/${clusterId}/containers/${containerId}/migrate`,
        body,
      ),
    onSuccess: (_data, variables) => {
      invalidateResourceLists(queryClient, variables.clusterId);
    },
  });
}

interface MigrateVMParams {
  clusterId: string;
  vmId: string;
  body: MigrateRequest;
}

export function useMigrateVM() {
  const queryClient = useQueryClient();

  return useMutation({
    mutationFn: ({ clusterId, vmId, body }: MigrateVMParams) =>
      apiClient.post<VMActionResponse>(
        apiPath`/api/v1/clusters/${clusterId}/vms/${vmId}/migrate`,
        body,
      ),
    onSuccess: (_data, variables) => {
      invalidateResourceLists(queryClient, variables.clusterId);
    },
  });
}

// --- Destroy ---

interface DestroyParams {
  clusterId: string;
  resourceId: string;
  kind: ResourceKind;
  /** Also remove the guest from replication, HA and backup jobs. */
  purge?: boolean;
  /** Also delete the guest's disks that its configuration no longer names. */
  destroyUnreferencedDisks?: boolean;
}

/**
 * `errorsShownByCaller`: the caller shows a failure itself and settles it
 * through useSaveOutcome, so the app's error toast stays out of it. Left
 * false, the toast reports it.
 */
export function useDestroyVM(errorsShownByCaller = false) {
  const queryClient = useQueryClient();

  return useMutation({
    ...(errorsShownByCaller ? errorsHandledLocally : {}),
    mutationFn: ({
      clusterId,
      resourceId,
      kind,
      purge,
      destroyUnreferencedDisks,
    }: DestroyParams) => {
      // A flag goes only when ticked, as the server forwards only what it gets.
      const flags = queryParams({
        purge: purge ? "true" : undefined,
        destroy_unreferenced_disks: destroyUnreferencedDisks
          ? "true"
          : undefined,
      });
      const base =
        kind === "ct"
          ? apiPath`/api/v1/clusters/${clusterId}/containers/${resourceId}?${flags}`
          : apiPath`/api/v1/clusters/${clusterId}/vms/${resourceId}?${flags}`;
      return apiClient.delete<VMActionResponse>(base);
    },
    onSuccess: (_data, variables) => {
      invalidateResourceLists(queryClient, variables.clusterId);
    },
  });
}

// --- Snapshots ---

export interface SnapshotCapability {
  supported: boolean;
  blocking_volumes: string[];
}

/** Proxmox's own guest-level snapshot feature check (the one the native PVE
 * UI uses to grey out its snapshot button), plus a best-effort list of the
 * volumes that block it. */
export function useSnapshotCapability(
  clusterId: string,
  resourceId: string,
  kind: ResourceKind,
  enabled: boolean,
) {
  return useQuery({
    queryKey: [
      "clusters",
      clusterId,
      kind === "ct" ? "containers" : "vms",
      resourceId,
      "snapshot-capability",
    ],
    queryFn: () =>
      apiClient.get<SnapshotCapability>(
        kind === "ct"
          ? apiPath`/api/v1/clusters/${clusterId}/containers/${resourceId}/snapshot-capability`
          : apiPath`/api/v1/clusters/${clusterId}/vms/${resourceId}/snapshot-capability`,
      ),
    enabled: enabled && clusterId.length > 0 && resourceId.length > 0,
    staleTime: 60_000,
  });
}

export function useSnapshots(
  clusterId: string,
  resourceId: string,
  kind: ResourceKind,
) {
  return useQuery({
    queryKey: [
      "clusters",
      clusterId,
      kind === "ct" ? "containers" : "vms",
      resourceId,
      "snapshots",
    ],
    queryFn: () =>
      apiClient.list<Snapshot>(
        kind === "ct"
          ? apiPath`/api/v1/clusters/${clusterId}/containers/${resourceId}/snapshots`
          : apiPath`/api/v1/clusters/${clusterId}/vms/${resourceId}/snapshots`,
      ),
    enabled: clusterId.length > 0 && resourceId.length > 0,
  });
}

/** Proxmox's answer to whether a guest has a feature (GET …/feature). */
export interface GuestFeature {
  has_feature: boolean;
  /** For clone and copy, the nodes a clone may go to; absent when Proxmox named none. */
  nodes?: string[];
}

/**
 * Whether the guest has `feature` in its current state, or in `snapname` when
 * one is given, as Proxmox's Clone window asks: clone for a linked clone, copy
 * for a full one.
 */
export function useGuestFeature(
  clusterId: string,
  resourceId: string,
  kind: ResourceKind,
  feature: "snapshot" | "clone" | "copy",
  snapname: string,
  enabled: boolean,
) {
  return useQuery({
    queryKey: [
      "clusters",
      clusterId,
      kind === "ct" ? "containers" : "vms",
      resourceId,
      "feature",
      feature,
      snapname,
    ],
    queryFn: () => {
      const params = new URLSearchParams({ feature });
      if (snapname !== "") params.set("snapname", snapname);
      return apiClient.get<GuestFeature>(
        kind === "ct"
          ? apiPath`/api/v1/clusters/${clusterId}/containers/${resourceId}/feature?${params}`
          : apiPath`/api/v1/clusters/${clusterId}/vms/${resourceId}/feature?${params}`,
      );
    },
    enabled: enabled && clusterId.length > 0 && resourceId.length > 0,
  });
}

interface CreateSnapshotParams {
  clusterId: string;
  resourceId: string;
  kind: ResourceKind;
  body: SnapshotRequest;
}

export function useCreateSnapshot() {
  const queryClient = useQueryClient();

  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({
      clusterId,
      resourceId,
      kind,
      body,
    }: CreateSnapshotParams) => {
      const base =
        kind === "ct"
          ? apiPath`/api/v1/clusters/${clusterId}/containers/${resourceId}/snapshots`
          : apiPath`/api/v1/clusters/${clusterId}/vms/${resourceId}/snapshots`;
      return apiClient.post<VMActionResponse>(base, body);
    },
    onSuccess: (_data, variables) => {
      const coll = variables.kind === "ct" ? "containers" : "vms";
      void queryClient.invalidateQueries({
        queryKey: [
          "clusters",
          variables.clusterId,
          coll,
          variables.resourceId,
          "snapshots",
        ],
      });
    },
  });
}

interface DeleteSnapshotParams {
  clusterId: string;
  resourceId: string;
  kind: ResourceKind;
  snapName: string;
}

export function useDeleteSnapshot() {
  const queryClient = useQueryClient();

  return useMutation({
    mutationFn: ({
      clusterId,
      resourceId,
      kind,
      snapName,
    }: DeleteSnapshotParams) => {
      const base =
        kind === "ct"
          ? apiPath`/api/v1/clusters/${clusterId}/containers/${resourceId}/snapshots/${snapName}`
          : apiPath`/api/v1/clusters/${clusterId}/vms/${resourceId}/snapshots/${snapName}`;
      return apiClient.delete<VMActionResponse>(base);
    },
    onSuccess: (_data, variables) => {
      const coll = variables.kind === "ct" ? "containers" : "vms";
      void queryClient.invalidateQueries({
        queryKey: [
          "clusters",
          variables.clusterId,
          coll,
          variables.resourceId,
          "snapshots",
        ],
      });
    },
  });
}

interface RollbackSnapshotParams {
  clusterId: string;
  resourceId: string;
  kind: ResourceKind;
  snapName: string;
}

export function useRollbackSnapshot() {
  const queryClient = useQueryClient();

  return useMutation({
    mutationFn: ({
      clusterId,
      resourceId,
      kind,
      snapName,
    }: RollbackSnapshotParams) => {
      const base =
        kind === "ct"
          ? apiPath`/api/v1/clusters/${clusterId}/containers/${resourceId}/snapshots/${snapName}/rollback`
          : apiPath`/api/v1/clusters/${clusterId}/vms/${resourceId}/snapshots/${snapName}/rollback`;
      return apiClient.post<VMActionResponse>(base, {});
    },
    onSuccess: (_data, variables) => {
      const coll = variables.kind === "ct" ? "containers" : "vms";
      void queryClient.invalidateQueries({
        queryKey: [
          "clusters",
          variables.clusterId,
          coll,
          variables.resourceId,
          "snapshots",
        ],
      });
      void queryClient.invalidateQueries({
        queryKey: ["clusters", variables.clusterId, "vms"],
      });
      void queryClient.invalidateQueries({
        queryKey: ["clusters", variables.clusterId, "containers"],
      });
    },
  });
}

// --- Disk Resize ---

interface ResizeDiskParams {
  clusterId: string;
  vmId: string;
  disk: string;
  size: string;
}

export function useResizeDisk() {
  const queryClient = useQueryClient();

  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({ clusterId, vmId, disk, size }: ResizeDiskParams) =>
      apiClient.post<VMActionResponse>(
        apiPath`/api/v1/clusters/${clusterId}/vms/${vmId}/disks/resize`,
        { disk, size },
      ),
    // A task's caller reads the config again once it has ended.
    onSuccess: (data, variables) => {
      if (data.upid) return;
      void queryClient.invalidateQueries({
        queryKey: [
          "clusters",
          variables.clusterId,
          "vms",
          variables.vmId,
          "config",
        ],
      });
    },
  });
}

// --- Create VM ---

interface CreateVMParams {
  clusterId: string;
  body: CreateVMRequest;
}

export function useCreateVM() {
  const queryClient = useQueryClient();

  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({ clusterId, body }: CreateVMParams) =>
      apiClient.post<VMActionResponse>(
        apiPath`/api/v1/clusters/${clusterId}/vms`,
        body,
      ),
    onSuccess: (_data, variables) => {
      invalidateResourceLists(queryClient, variables.clusterId);
    },
  });
}

// --- Create Container ---

interface CreateContainerParams {
  clusterId: string;
  body: CreateCTRequest;
}

export function useCreateContainer() {
  const queryClient = useQueryClient();

  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({ clusterId, body }: CreateContainerParams) =>
      apiClient.post<VMActionResponse>(
        apiPath`/api/v1/clusters/${clusterId}/containers`,
        body,
      ),
    onSuccess: (_data, variables) => {
      invalidateResourceLists(queryClient, variables.clusterId);
    },
  });
}

// --- VM Config (Cloud-Init) ---

export function useVMConfig(clusterId: string, vmId: string) {
  return useQuery({
    queryKey: ["clusters", clusterId, "vms", vmId, "config"],
    queryFn: () =>
      apiClient.get<VMConfig>(
        apiPath`/api/v1/clusters/${clusterId}/vms/${vmId}/config`,
      ),
    enabled: clusterId.length > 0 && vmId.length > 0,
  });
}

/**
 * The VM's pending changes (GET …/pending), for the config read whose digest
 * is `digest`. Both describe one file, so keyed by it: a config read again
 * that has changed (a start applies the queue) has its pending rows read
 * again, and a config write, which invalidates the config's key, takes these
 * with it. A read by someone without manage:vm has no digest (the server
 * withholds it), so "" is a key too.
 */
export function useVMPending(
  clusterId: string,
  vmId: string,
  digest: string,
  configLoaded: boolean,
) {
  return useQuery({
    queryKey: ["clusters", clusterId, "vms", vmId, "config", "pending", digest],
    queryFn: () =>
      apiClient.list<PendingConfigRow>(
        apiPath`/api/v1/clusters/${clusterId}/vms/${vmId}/pending`,
      ),
    // Once the config read is in; a viewer's read has no digest, so "" is a key.
    enabled: clusterId.length > 0 && vmId.length > 0 && configLoaded,
  });
}

/**
 * The VM's cloud-init options as its config drive has them (GET …/cloudinit):
 * a row with `pending` or `delete` is not in the image yet. Under the config
 * key, so a config write refreshes it.
 */
export function useVMCloudInit(clusterId: string, vmId: string) {
  return useQuery({
    queryKey: ["clusters", clusterId, "vms", vmId, "config", "cloudinit"],
    queryFn: () =>
      apiClient.list<PendingConfigRow>(
        apiPath`/api/v1/clusters/${clusterId}/vms/${vmId}/cloudinit`,
      ),
    enabled: clusterId.length > 0 && vmId.length > 0,
  });
}

/** Regenerates the VM's cloud-init drive from its configuration. */
export function useRegenerateVMCloudInit() {
  const queryClient = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({ clusterId, vmId }: { clusterId: string; vmId: string }) =>
      apiClient.put<{ status: string }>(
        apiPath`/api/v1/clusters/${clusterId}/vms/${vmId}/cloudinit`,
        {},
      ),
    onSuccess: (_data, variables) => {
      void queryClient.invalidateQueries({
        queryKey: [
          "clusters",
          variables.clusterId,
          "vms",
          variables.vmId,
          "config",
          "cloudinit",
        ],
      });
    },
  });
}

/**
 * The container's pending changes (GET …/pending), keyed like useVMPending by
 * the digest of the config read they belong to. A viewer's read of a container
 * with an env has no digest (the server withholds it), so "" is a key too.
 */
export function useContainerPending(
  clusterId: string,
  ctId: string,
  digest: string,
  configLoaded: boolean,
) {
  return useQuery({
    queryKey: [...containerConfigKey(clusterId, ctId), "pending", digest],
    queryFn: () =>
      apiClient.list<PendingConfigRow>(
        apiPath`/api/v1/clusters/${clusterId}/containers/${ctId}/pending`,
      ),
    // Once the config read is in: its digest is the key, so asking sooner
    // asks twice.
    enabled: clusterId.length > 0 && ctId.length > 0 && configLoaded,
  });
}

/**
 * Revert a container's queued changes: the config write carrying `revert`
 * (and the digest), nothing else. Its own hook so a Save's single way out of
 * the Resources panel stays the one that confirms a volume delete.
 */
export function useRevertContainerConfig() {
  const queryClient = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({
      clusterId,
      ctId,
      keys,
      digest,
    }: {
      clusterId: string;
      ctId: string;
      keys: readonly string[];
      digest: string;
    }) =>
      apiClient.put<{ status: string }>(
        apiPath`/api/v1/clusters/${clusterId}/containers/${ctId}/config`,
        { fields: containerRevertFields(keys, digest) },
      ),
    onSuccess: (_data, variables) => {
      void queryClient.invalidateQueries({
        queryKey: [
          "clusters",
          variables.clusterId,
          "containers",
          variables.ctId,
        ],
      });
    },
  });
}

// --- Container Config ---

// The key a container's config is cached under. The resources panel reads
// that cache directly when it checks a Save, so both use this one builder.
export function containerConfigKey(clusterId: string, ctId: string) {
  return ["clusters", clusterId, "containers", ctId, "config"];
}

export function useContainerConfig(clusterId: string, ctId: string) {
  return useQuery({
    queryKey: containerConfigKey(clusterId, ctId),
    queryFn: () =>
      apiClient.get<VMConfig>(
        apiPath`/api/v1/clusters/${clusterId}/containers/${ctId}/config`,
      ),
    enabled: clusterId.length > 0 && ctId.length > 0,
  });
}

// --- Container Disk Resize ---

interface ResizeContainerDiskParams {
  clusterId: string;
  ctId: string;
  disk: string;
  size: string;
}

export function useResizeContainerDisk() {
  const queryClient = useQueryClient();

  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({ clusterId, ctId, disk, size }: ResizeContainerDiskParams) =>
      apiClient.post<VMActionResponse>(
        apiPath`/api/v1/clusters/${clusterId}/containers/${ctId}/disks/resize`,
        { disk, size },
      ),
    // The resize is a task: its caller reads the config again once it has
    // ended. An answer with no task has resized already.
    onSuccess: (data, variables) => {
      if (data.upid) return;
      void queryClient.invalidateQueries({
        queryKey: containerConfigKey(variables.clusterId, variables.ctId),
      });
    },
  });
}

interface SetVMConfigParams {
  clusterId: string;
  vmId: string;
  fields: Record<string, string>;
}

export function useSetVMConfig() {
  const queryClient = useQueryClient();

  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({ clusterId, vmId, fields }: SetVMConfigParams) =>
      apiClient.put<{ status: string }>(
        apiPath`/api/v1/clusters/${clusterId}/vms/${vmId}/config`,
        { fields },
      ),
    onSuccess: (_data, variables) => {
      void queryClient.invalidateQueries({
        queryKey: [
          "clusters",
          variables.clusterId,
          "vms",
          variables.vmId,
          "config",
        ],
      });
    },
  });
}

interface SetResourceConfigParams {
  clusterId: string;
  resourceId: string;
  kind: "vm" | "ct";
  fields: Record<string, string>;
}

/**
 * `errorsShownByCaller`: the caller shows a failure itself and settles it
 * through useSaveOutcome, so the app's error toast stays out of it. Left
 * false, the toast reports it.
 */
export function useSetResourceConfig(errorsShownByCaller = false) {
  const queryClient = useQueryClient();

  return useMutation({
    ...(errorsShownByCaller ? errorsHandledLocally : {}),
    mutationFn: ({
      clusterId,
      resourceId,
      kind,
      fields,
    }: SetResourceConfigParams) => {
      const path =
        kind === "ct"
          ? apiPath`/api/v1/clusters/${clusterId}/containers/${resourceId}/config`
          : apiPath`/api/v1/clusters/${clusterId}/vms/${resourceId}/config`;
      return apiClient.put<{ status: string }>(path, { fields });
    },
    onSuccess: (_data, variables) => {
      const coll = variables.kind === "ct" ? "containers" : "vms";
      const qk = ["clusters", variables.clusterId, coll, variables.resourceId];
      // Optimistically patch the cached VM/CT with new name if present
      const nameField =
        variables.kind === "ct"
          ? variables.fields["hostname"]
          : variables.fields["name"];
      if (nameField) {
        queryClient.setQueryData<VMResponse>(qk, (old) =>
          old ? { ...old, name: nameField } : old,
        );
      }
      void queryClient.invalidateQueries({ queryKey: qk });
      invalidateResourceLists(queryClient, variables.clusterId);
    },
  });
}

// --- Task History ---

export interface TaskHistoryEntry {
  id: string;
  cluster_id: string;
  upid: string;
  description: string;
  status: string;
  exit_status: string;
  node: string;
  task_type: string;
  progress: number | null;
  started_at: string;
  finished_at: string | null;
}

export function useTaskHistory(): UseQueryResult<TaskHistoryEntry[]> {
  const refetchInterval = useRefreshInterval(60_000);
  return useQuery({
    queryKey: ["task-history"],
    queryFn: () => apiClient.list<TaskHistoryEntry>(apiPath`/api/v1/tasks`),
    refetchInterval, // WS events handle immediate updates; polling is a safety fallback
  });
}

export function useClearTaskHistory() {
  const queryClient = useQueryClient();

  return useMutation({
    mutationFn: () =>
      apiClient.delete<{ status: string }>(apiPath`/api/v1/tasks`),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["task-history"] });
    },
  });
}

// --- Guest Agent ---

export interface GuestIPAddress {
  "ip-address": string;
  "ip-address-type": string;
  prefix: number;
}

export interface GuestNetworkInterface {
  name: string;
  "hardware-address": string;
  "ip-addresses": GuestIPAddress[] | null;
}

export interface GuestOSInfo {
  name: string;
  "kernel-version": string;
  "kernel-release": string;
  machine: string;
  id: string;
  "pretty-name": string;
  version: string;
  "version-id": string;
}

export interface GuestAgentResponse {
  running: boolean;
  os_info?: GuestOSInfo;
  /** The agent's get-host-name answer; os_info.name is the OS, not this. */
  hostname?: string;
  network_interfaces?: GuestNetworkInterface[];
}

export function useGuestAgentInfo(
  clusterId: string,
  vmId: string,
  enabled: boolean,
) {
  return useQuery({
    queryKey: ["clusters", clusterId, "vms", vmId, "agent"],
    queryFn: () =>
      apiClient.get<GuestAgentResponse>(
        apiPath`/api/v1/clusters/${clusterId}/vms/${vmId}/agent`,
      ),
    enabled: enabled && clusterId.length > 0 && vmId.length > 0,
    // Its own rate, not the preference's: this poll is how the card notices
    // the agent coming up after a boot.
    refetchInterval: 30_000,
  });
}

// --- Block Jobs ---

/** One of a running VM's QEMU block jobs, as its monitor lists it. */
export interface BlockJob {
  type: string;
  device: string;
  completed: number;
  total: number;
  speed_limit: number;
}

export interface BlockJobsResponse {
  running: boolean;
  jobs: BlockJob[];
  /** Lines QEMU printed in a shape Nexara does not know, verbatim. */
  unparsed: string[];
}

/**
 * How often the block jobs are reread: often while one runs, else slowly, and
 * rarely after a failed read — a QEMU that did not answer holds one of the
 * node's few pvedaemon workers for as long as PVE waits on it.
 */
const BLOCK_JOBS_ACTIVE_MS = 3_000;
const BLOCK_JOBS_IDLE_MS = 15_000;
const BLOCK_JOBS_FAILED_MS = 60_000;

export function useBlockJobs(
  clusterId: string,
  vmId: string,
  enabled: boolean,
) {
  return useQuery({
    queryKey: ["clusters", clusterId, "vms", vmId, "block-jobs"],
    queryFn: () =>
      apiClient.get<BlockJobsResponse>(
        apiPath`/api/v1/clusters/${clusterId}/vms/${vmId}/block-jobs`,
      ),
    enabled: enabled && clusterId.length > 0 && vmId.length > 0,
    refetchInterval: (query) => {
      if (query.state.status === "error") return BLOCK_JOBS_FAILED_MS;
      return (query.state.data?.jobs.length ?? 0) > 0
        ? BLOCK_JOBS_ACTIVE_MS
        : BLOCK_JOBS_IDLE_MS;
    },
    retry: false,
  });
}

// --- Disk Move ---

interface MoveDiskParams {
  clusterId: string;
  vmId: string;
  disk: string;
  storage: string;
  deleteOriginal: boolean;
  /** Target image format; omit to let the target storage decide. */
  format?: string;
  /** Copy throttle in KiB/s; omit or 0 for the storage default. */
  bwlimitKib?: number;
}

export function useMoveDisk() {
  const queryClient = useQueryClient();

  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({
      clusterId,
      vmId,
      disk,
      storage,
      deleteOriginal,
      format,
      bwlimitKib,
    }: MoveDiskParams) =>
      apiClient.post<VMActionResponse>(
        apiPath`/api/v1/clusters/${clusterId}/vms/${vmId}/disks/move`,
        {
          disk,
          storage,
          delete: deleteOriginal,
          format: format ?? "",
          bwlimit_kib: bwlimitKib ?? 0,
        },
      ),
    onSuccess: (_data, variables) => {
      void queryClient.invalidateQueries({
        queryKey: [
          "clusters",
          variables.clusterId,
          "vms",
          variables.vmId,
          "config",
        ],
      });
      invalidateResourceLists(queryClient, variables.clusterId);
      void queryClient.invalidateQueries({
        queryKey: ["clusters", variables.clusterId, "storage"],
      });
    },
  });
}

// --- Container Volume Move ---

interface MoveContainerVolumeParams {
  clusterId: string;
  ctId: string;
  volume: string;
  storage: string;
  deleteOriginal: boolean;
  /** Copy throttle in KiB/s; omit or 0 for the storage default. */
  bwlimitKib?: number;
}

export function useMoveContainerVolume() {
  const queryClient = useQueryClient();

  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({
      clusterId,
      ctId,
      volume,
      storage,
      deleteOriginal,
      bwlimitKib,
    }: MoveContainerVolumeParams) =>
      apiClient.post<VMActionResponse>(
        apiPath`/api/v1/clusters/${clusterId}/containers/${ctId}/volumes/move`,
        {
          volume,
          storage,
          delete: deleteOriginal,
          bwlimit_kib: bwlimitKib ?? 0,
        },
      ),
    onSuccess: (_data, variables) => {
      void queryClient.invalidateQueries({
        queryKey: [
          "clusters",
          variables.clusterId,
          "containers",
          variables.ctId,
          "config",
        ],
      });
      invalidateResourceLists(queryClient, variables.clusterId);
      void queryClient.invalidateQueries({
        queryKey: ["clusters", variables.clusterId, "storage"],
      });
    },
  });
}

// --- Disk and volume reassign (to another guest) ---

interface ReassignParams {
  kind: "vm" | "ct";
  clusterId: string;
  guestId: string;
  /** The target guest's row id, to refresh its config too. */
  targetGuestId: string;
  key: string;
  targetVmid: number;
  targetKey: string;
  /** The digests of the two configs the form was built on. */
  digest: string;
  targetDigest: string;
}

export function useReassignGuestVolume() {
  const queryClient = useQueryClient();

  return useMutation({
    ...errorsHandledLocally,
    mutationFn: (p: ReassignParams) => {
      const common = {
        target_vmid: p.targetVmid,
        digest: p.digest,
        target_digest: p.targetDigest,
      };
      return p.kind === "vm"
        ? apiClient.post<VMActionResponse>(
            apiPath`/api/v1/clusters/${p.clusterId}/vms/${p.guestId}/disks/reassign`,
            { ...common, disk: p.key, target_disk: p.targetKey },
          )
        : apiClient.post<VMActionResponse>(
            apiPath`/api/v1/clusters/${p.clusterId}/containers/${p.guestId}/volumes/reassign`,
            { ...common, volume: p.key, target_volume: p.targetKey },
          );
    },
    onSuccess: (_data, p) => {
      const list = p.kind === "vm" ? "vms" : "containers";
      for (const id of [p.guestId, p.targetGuestId]) {
        void queryClient.invalidateQueries({
          queryKey: ["clusters", p.clusterId, list, id, "config"],
        });
      }
      invalidateResourceLists(queryClient, p.clusterId);
      void queryClient.invalidateQueries({
        queryKey: ["clusters", p.clusterId, "storage"],
      });
    },
  });
}

// --- Disk Attach/Detach ---

interface AttachDiskParams {
  clusterId: string;
  vmId: string;
  bus: string;
  index: number;
  storage: string;
  size: string;
  format?: string;
}

export function useAttachDisk() {
  const queryClient = useQueryClient();

  return useMutation({
    mutationFn: ({
      clusterId,
      vmId,
      bus,
      index,
      storage,
      size,
      format,
    }: AttachDiskParams) =>
      apiClient.post<VMActionResponse>(
        apiPath`/api/v1/clusters/${clusterId}/vms/${vmId}/disks/attach`,
        { bus, index, storage, size, format },
      ),
    onSuccess: (_data, variables) => {
      void queryClient.invalidateQueries({
        queryKey: [
          "clusters",
          variables.clusterId,
          "vms",
          variables.vmId,
          "config",
        ],
      });
    },
  });
}

interface DetachDiskParams {
  clusterId: string;
  vmId: string;
  disk: string;
}

export function useDetachDisk() {
  const queryClient = useQueryClient();

  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({ clusterId, vmId, disk }: DetachDiskParams) =>
      apiClient.post<VMActionResponse>(
        apiPath`/api/v1/clusters/${clusterId}/vms/${vmId}/disks/detach`,
        { disk },
      ),
    // What useMoveDisk refreshes, for the same reason: a detach can free a
    // storage volume (an unusedN or vmstate key, or a cloud-init drive), so
    // the storage views and the resource lists are stale along with the VM's
    // config.
    onSuccess: (_data, variables) => {
      void queryClient.invalidateQueries({
        queryKey: [
          "clusters",
          variables.clusterId,
          "vms",
          variables.vmId,
          "config",
        ],
      });
      invalidateResourceLists(queryClient, variables.clusterId);
      void queryClient.invalidateQueries({
        queryKey: ["clusters", variables.clusterId, "storage"],
      });
    },
  });
}

// --- Scheduled Tasks ---

export interface ScheduledTask {
  id: string;
  cluster_id: string;
  resource_type: string;
  resource_id: string;
  node: string;
  action: string;
  schedule: string;
  params: Record<string, unknown>;
  enabled: boolean;
  last_run_at: string | null;
  next_run_at: string | null;
  /** null until the first run; see ScheduleLastStatus (lib/schedule-status)
   *  for the values. A plain string on the wire: one this build does not
   *  know shows as failed. */
  last_status: string | null;
  /** Why the last run failed — Proxmox's exit status when the task it started
   *  failed, Nexara's own note when it could not follow the task to its end,
   *  or why the run never reached Proxmox — and why the schedule was
   *  disabled, if it was. */
  last_error: string | null;
  created_at: string;
  updated_at: string;
}

/** How often the schedule list is re-read while some row's run is in flight. */
export const SCHEDULE_IN_FLIGHT_POLL_MS = 10_000;

/**
 * The cluster's scheduled tasks. `shown` picks the rows the caller displays —
 * the Schedules tab shows one guest's — and only those decide whether the list
 * polls: another guest's run must not keep this tab re-reading.
 */
export function useScheduledTasks(
  clusterId: string,
  shown: (schedule: ScheduledTask) => boolean,
) {
  // When this view first saw each run in flight (InFlightSightings): the
  // polling bound below is timed on the browser's own clock from that moment.
  // One map per mounted view, created once; the refetchInterval below updates
  // it in place, and it never drives a render.
  const [seen] = useState<InFlightSightings>(() => new Map());
  return useQuery({
    queryKey: ["clusters", clusterId, "schedules"],
    queryFn: () =>
      apiClient.list<ScheduledTask>(
        apiPath`/api/v1/clusters/${clusterId}/schedules`,
      ),
    enabled: clusterId.length > 0,
    // A task starting or ending invalidates this list (task_created /
    // task_update), and so does a run settling (schedule_change, which the
    // scheduler publishes for each run it settles; see useEventInvalidation).
    // Polling is the fallback for when that last event is missed: while a
    // shown row is in flight (isRunInFlight: an enabled schedule's run) the
    // list re-reads itself, for up to 30 minutes from when this view first
    // saw that run, and stops once none is.
    refetchInterval: (query) =>
      anyRunInFlight((query.state.data ?? []).filter(shown), Date.now(), seen)
        ? SCHEDULE_IN_FLIGHT_POLL_MS
        : false,
  });
}

interface CreateScheduleParams {
  clusterId: string;
  body: {
    resource_type: string;
    resource_id: string;
    node: string;
    action: string;
    schedule: string;
    params: Record<string, unknown>;
    enabled: boolean;
  };
}

export function useCreateSchedule() {
  const queryClient = useQueryClient();

  return useMutation({
    mutationFn: ({ clusterId, body }: CreateScheduleParams) =>
      apiClient.post<ScheduledTask>(
        apiPath`/api/v1/clusters/${clusterId}/schedules`,
        body,
      ),
    onSuccess: (_data, variables) => {
      void queryClient.invalidateQueries({
        queryKey: ["clusters", variables.clusterId, "schedules"],
      });
    },
  });
}

interface DeleteScheduleParams {
  clusterId: string;
  scheduleId: string;
}

export function useDeleteSchedule() {
  const queryClient = useQueryClient();

  return useMutation({
    mutationFn: ({ clusterId, scheduleId }: DeleteScheduleParams) =>
      apiClient.delete<{ status: string }>(
        apiPath`/api/v1/clusters/${clusterId}/schedules/${scheduleId}`,
      ),
    onSuccess: (_data, variables) => {
      void queryClient.invalidateQueries({
        queryKey: ["clusters", variables.clusterId, "schedules"],
      });
    },
  });
}

// --- Node Hardware Devices ---

export interface NodeUSBDevice {
  busnum: number;
  devnum: number;
  port: string;
  prodid: string;
  vendid: string;
  product: string;
  manufacturer: string;
  speed: string;
  class: number;
  usbpath: string;
  level: number;
}

/**
 * A PCI device from GET …/hardware/pci, as Proxmox's lspci reports it:
 * `id` is domain:bus:slot.function; `vendor`, `device` and the subsystem ids
 * are "0x"-prefixed hex; `iommugroup` is -1 when the device is in none; `mdev`
 * is set when it can provide mediated devices.
 */
export interface NodePCIDevice {
  id: string;
  class: string;
  device_name: string;
  vendor_name: string;
  device: string;
  vendor: string;
  iommugroup: number;
  subsystem_device?: string;
  subsystem_vendor?: string;
  subsystem_device_name?: string;
  subsystem_vendor_name?: string;
  mdev?: boolean;
  /** An SR-IOV virtual function's physical function (pve-common 9.1.12). */
  physfn?: string;
  /** A physical function's virtual functions, by sysfs link name (virtfn0 …). */
  virtfns?: Record<string, string>;
}

export function useNodeUSBDevices(clusterId: string, nodeName: string) {
  return useQuery({
    queryKey: ["clusters", clusterId, "nodes", nodeName, "hardware", "usb"],
    queryFn: () =>
      apiClient.list<NodeUSBDevice>(
        apiPath`/api/v1/clusters/${clusterId}/nodes/${nodeName}/hardware/usb`,
      ),
    enabled: clusterId.length > 0 && nodeName.length > 0,
    staleTime: 30_000,
  });
}

export function useNodePCIDevices(clusterId: string, nodeName: string) {
  return useQuery({
    queryKey: ["clusters", clusterId, "nodes", nodeName, "hardware", "pci"],
    queryFn: () =>
      apiClient.list<NodePCIDevice>(
        apiPath`/api/v1/clusters/${clusterId}/nodes/${nodeName}/hardware/pci`,
      ),
    enabled: clusterId.length > 0 && nodeName.length > 0,
    staleTime: 30_000,
  });
}

/**
 * A mediated device type a PCI device offers (GET …/hardware/pci/:id/mdev):
 * how many instances of it are still free, the driver's description, and a
 * name where the driver gives one.
 */
export interface NodePCIMdevType {
  type: string;
  available: number;
  description: string;
  name?: string;
}

/**
 * The mdev types of `source` on the node, a PCI address or a PCI mapping's id,
 * as Proxmox's PCI dialog lists them for MDev Type. Not asked while empty.
 */
export function useNodePCIMdevTypes(
  clusterId: string,
  nodeName: string,
  source: string,
) {
  return useQuery({
    queryKey: [
      "clusters",
      clusterId,
      "nodes",
      nodeName,
      "hardware",
      "pci",
      source,
      "mdev",
    ],
    queryFn: () =>
      apiClient.list<NodePCIMdevType>(
        apiPath`/api/v1/clusters/${clusterId}/nodes/${nodeName}/hardware/pci/${source}/mdev`,
      ),
    enabled: clusterId.length > 0 && nodeName.length > 0 && source.length > 0,
    staleTime: 30_000,
  });
}

export function useSetVMPool(clusterId: string, vmId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (pool: string) =>
      apiClient.put<{ pool: string }>(
        apiPath`/api/v1/clusters/${clusterId}/vms/${vmId}/pool`,
        { pool },
      ),
    onSuccess: () => {
      void qc.invalidateQueries({
        queryKey: ["clusters", clusterId, "vms", vmId],
      });
      invalidateResourceLists(qc, clusterId);
    },
  });
}
