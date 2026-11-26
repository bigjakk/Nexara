import { useQuery, useMutation, useQueryClient } from "@tanstack/react-query";
import { apiClient } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";
import { errorsHandledLocally } from "@/hooks/useSaveOutcome";
import { signedInUserID } from "@/stores/pbs-key-store";
import type {
  RollingUpdateJob,
  RollingUpdateNode,
  AptChangelogGroup,
  AptPackage,
  AptPackageVersion,
  CreateRollingUpdateRequest,
  HAPreFlightReport,
  SSHCredential,
  SSHTestResponse,
  SSHKnownHost,
} from "@/types/api";

export function useRollingUpdateJobs(clusterId: string) {
  return useQuery({
    queryKey: ["rolling-update-jobs", clusterId],
    queryFn: () =>
      apiClient.list<RollingUpdateJob>(
        apiPath`/api/v1/clusters/${clusterId}/rolling-updates?limit=50`,
      ),
    enabled: !!clusterId,
  });
}

export function useRollingUpdateJob(clusterId: string, jobId: string) {
  return useQuery({
    queryKey: ["rolling-update-job", clusterId, jobId],
    queryFn: () =>
      apiClient.get<RollingUpdateJob>(
        apiPath`/api/v1/clusters/${clusterId}/rolling-updates/${jobId}`,
      ),
    enabled: !!clusterId && !!jobId,
    refetchInterval: (query) => {
      const data = query.state.data;
      if (!data) return false;
      return data.status === "running" || data.status === "paused"
        ? 5000
        : false;
    },
  });
}

export function useRollingUpdateNodes(clusterId: string, jobId: string) {
  return useQuery({
    queryKey: ["rolling-update-nodes", clusterId, jobId],
    queryFn: () =>
      apiClient.list<RollingUpdateNode>(
        apiPath`/api/v1/clusters/${clusterId}/rolling-updates/${jobId}/nodes`,
      ),
    enabled: !!clusterId && !!jobId,
    refetchInterval: (query) => {
      const data = query.state.data;
      if (!data) return false;
      const hasActive = data.some(
        (n) =>
          n.step === "draining" ||
          n.step === "awaiting_upgrade" ||
          n.step === "upgrading" ||
          n.step === "rebooting" ||
          n.step === "health_check" ||
          n.step === "restoring",
      );
      return hasActive ? 5000 : false;
    },
  });
}

export function useCreateRollingUpdateJob() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({
      clusterId,
      ...body
    }: CreateRollingUpdateRequest & { clusterId: string }) =>
      apiClient.post<RollingUpdateJob>(
        apiPath`/api/v1/clusters/${clusterId}/rolling-updates`,
        body,
      ),
    onSuccess: (_data, vars) => {
      void qc.invalidateQueries({
        queryKey: ["rolling-update-jobs", vars.clusterId],
      });
    },
  });
}

/**
 * Create a one-node in-place update job and start it, as a single operation.
 *
 * Both calls live in one mutationFn on purpose. Chaining them through the
 * create's `onSuccess` looked equivalent and was not: TanStack only invokes
 * per-call callbacks while the observer still has listeners, so unmounting the
 * component drops them silently. The panel lives inside a Radix tab, which
 * unmounts on tab switch — so clicking Update and then switching tabs while the
 * POST was in flight left the job created but never started.
 *
 * That failure is worse than it sounds. HasRunningJobForCluster counts
 * 'pending' as active, so one orphan job makes every later rolling update on
 * that cluster — this panel and the cluster-wide wizard both — refuse with
 * "A rolling update job is already active", until someone finds and cancels a
 * job they never knew existed. Awaiting both calls inside the mutation means
 * neither can be stranded by a render.
 */
export function useStartInPlaceNodeUpdate() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async ({
      clusterId,
      nodeName,
    }: {
      clusterId: string;
      nodeName: string;
    }) => {
      const job = await apiClient.post<RollingUpdateJob>(
        apiPath`/api/v1/clusters/${clusterId}/rolling-updates`,
        {
          nodes: [nodeName],
          parallelism: 1,
          // In place: no migration, no target node needed, guests keep running.
          drain_guests: false,
          // Nothing was moved, so there is nothing to move back. Explicit
          // rather than defaulted so the intent survives a default change.
          auto_restore_guests: false,
          // Not requested, and for an in-place job that is binding: the
          // orchestrator defers any reboot apt asks for and flags the node.
          reboot_after_update: false,
          auto_upgrade: true,
          package_excludes: [],
          ha_policy: "warn",
        },
      );
      await apiClient.post<RollingUpdateJob>(
        apiPath`/api/v1/clusters/${clusterId}/rolling-updates/${job.id}/start`,
      );
      return job;
    },
    onSettled: (_data, _err, vars) => {
      void qc.invalidateQueries({
        queryKey: ["rolling-update-jobs", vars.clusterId],
      });
      // The node's pending-package list is now stale — the upgrade is about to
      // remove the very rows the panel is still showing next to an armed
      // button. Without this it keeps them for the 5 minute staleTime, and a
      // second click creates a job that immediately skips the node.
      void qc.invalidateQueries({
        queryKey: ["node-packages", vars.clusterId, vars.nodeName],
      });
    },
  });
}

export function useStartRollingUpdateJob() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ clusterId, jobId }: { clusterId: string; jobId: string }) =>
      apiClient.post<RollingUpdateJob>(
        apiPath`/api/v1/clusters/${clusterId}/rolling-updates/${jobId}/start`,
      ),
    onSuccess: (_data, vars) => {
      void qc.invalidateQueries({
        queryKey: ["rolling-update-jobs", vars.clusterId],
      });
      void qc.invalidateQueries({
        queryKey: ["rolling-update-job", vars.clusterId, vars.jobId],
      });
    },
  });
}

export function useCancelRollingUpdateJob() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ clusterId, jobId }: { clusterId: string; jobId: string }) =>
      apiClient.post(
        apiPath`/api/v1/clusters/${clusterId}/rolling-updates/${jobId}/cancel`,
      ),
    onSuccess: (_data, vars) => {
      void qc.invalidateQueries({
        queryKey: ["rolling-update-jobs", vars.clusterId],
      });
      void qc.invalidateQueries({
        queryKey: ["rolling-update-job", vars.clusterId, vars.jobId],
      });
    },
  });
}

export function usePauseRollingUpdateJob() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ clusterId, jobId }: { clusterId: string; jobId: string }) =>
      apiClient.post(
        apiPath`/api/v1/clusters/${clusterId}/rolling-updates/${jobId}/pause`,
      ),
    onSuccess: (_data, vars) => {
      void qc.invalidateQueries({
        queryKey: ["rolling-update-jobs", vars.clusterId],
      });
      void qc.invalidateQueries({
        queryKey: ["rolling-update-job", vars.clusterId, vars.jobId],
      });
    },
  });
}

export function useResumeRollingUpdateJob() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ clusterId, jobId }: { clusterId: string; jobId: string }) =>
      apiClient.post(
        apiPath`/api/v1/clusters/${clusterId}/rolling-updates/${jobId}/resume`,
      ),
    onSuccess: (_data, vars) => {
      void qc.invalidateQueries({
        queryKey: ["rolling-update-jobs", vars.clusterId],
      });
      void qc.invalidateQueries({
        queryKey: ["rolling-update-job", vars.clusterId, vars.jobId],
      });
    },
  });
}

export function useConfirmNodeUpgrade() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({
      clusterId,
      jobId,
      nodeId,
    }: {
      clusterId: string;
      jobId: string;
      nodeId: string;
    }) =>
      apiClient.post(
        apiPath`/api/v1/clusters/${clusterId}/rolling-updates/${jobId}/nodes/${nodeId}/confirm-upgrade`,
      ),
    onSuccess: (_data, vars) => {
      void qc.invalidateQueries({
        queryKey: ["rolling-update-nodes", vars.clusterId, vars.jobId],
      });
      void qc.invalidateQueries({
        queryKey: ["rolling-update-job", vars.clusterId, vars.jobId],
      });
    },
  });
}

export function useSkipNode() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({
      clusterId,
      jobId,
      nodeId,
    }: {
      clusterId: string;
      jobId: string;
      nodeId: string;
    }) =>
      apiClient.post(
        apiPath`/api/v1/clusters/${clusterId}/rolling-updates/${jobId}/nodes/${nodeId}/skip`,
      ),
    onSuccess: (_data, vars) => {
      void qc.invalidateQueries({
        queryKey: ["rolling-update-nodes", vars.clusterId, vars.jobId],
      });
      void qc.invalidateQueries({
        queryKey: ["rolling-update-job", vars.clusterId, vars.jobId],
      });
    },
  });
}

export function useNodePackagePreview(clusterId: string, nodeName: string) {
  return useQuery({
    queryKey: ["node-packages", clusterId, nodeName],
    queryFn: () =>
      apiClient.list<AptPackage>(
        apiPath`/api/v1/clusters/${clusterId}/nodes/${nodeName}/packages`,
      ),
    enabled: !!clusterId && !!nodeName,
  });
}

/** Proxmox's Refresh: apt-get update on the node, a task. */
export function useRefreshNodePackages(clusterId: string, nodeName: string) {
  return useMutation({
    mutationFn: () =>
      apiClient.post<{ status: string; upid: string }>(
        apiPath`/api/v1/clusters/${clusterId}/nodes/${nodeName}/packages/refresh`,
      ),
  });
}

/** A pending package's changelog, read while `pkg` is set. */
export function useNodePackageChangelog(
  clusterId: string,
  nodeName: string,
  pkg: AptPackage | null,
) {
  const query = new URLSearchParams({
    name: pkg?.Package ?? "",
    version: pkg?.Version ?? "",
  });
  return useQuery({
    queryKey: [
      "node-packages",
      clusterId,
      nodeName,
      "changelog",
      query.toString(),
    ],
    queryFn: () =>
      apiClient.get<{ changelog: string }>(
        apiPath`/api/v1/clusters/${clusterId}/nodes/${nodeName}/packages/changelog?${query}`,
      ),
    enabled: pkg !== null,
    staleTime: Infinity,
  });
}

/** Proxmox's All Changelogs of the node (pve-manager 9.3), read while `enabled`. */
export function useNodeUpdateChangelogs(
  clusterId: string,
  nodeName: string,
  enabled: boolean,
) {
  return useQuery({
    queryKey: ["node-packages", clusterId, nodeName, "changelogs"],
    queryFn: () =>
      apiClient.list<AptChangelogGroup>(
        apiPath`/api/v1/clusters/${clusterId}/nodes/${nodeName}/packages/changelogs`,
      ),
    enabled,
  });
}

/** Proxmox's Package versions of the node, read while `enabled`. */
export function useNodePackageVersions(
  clusterId: string,
  nodeName: string,
  enabled: boolean,
) {
  return useQuery({
    queryKey: ["node-packages", clusterId, nodeName, "versions"],
    queryFn: () =>
      apiClient.list<AptPackageVersion>(
        apiPath`/api/v1/clusters/${clusterId}/nodes/${nodeName}/packages/versions`,
      ),
    enabled,
  });
}

export function usePreflightHA() {
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({
      clusterId,
      nodes,
      parallelism,
      with_local_disks,
    }: {
      clusterId: string;
      nodes: string[];
      parallelism?: number;
      /** Off, the pre-flight names the VMs whose migration fails without it. */
      with_local_disks?: boolean;
    }) =>
      apiClient.post<HAPreFlightReport>(
        apiPath`/api/v1/clusters/${clusterId}/rolling-updates/preflight-ha`,
        { nodes, parallelism: parallelism ?? 1, with_local_disks },
      ),
  });
}

// --- SSH Credential Hooks ---

export function useSSHCredentials(clusterId: string) {
  return useQuery({
    queryKey: ["ssh-credentials", clusterId],
    queryFn: () =>
      apiClient.get<SSHCredential | null>(
        apiPath`/api/v1/clusters/${clusterId}/ssh-credentials`,
      ),
    enabled: !!clusterId,
  });
}

/**
 * Whether the cluster has an SSH credential, answered to whoever may run what
 * needs it (manage:node, manage:rolling_update or manage:ssh_credentials),
 * unlike useSSHCredentials, whose read needs manage:ssh_credentials. A failed
 * read is "could not check", never "none". Under ["ssh-credentials", id], so
 * a save or delete of the credential refreshes it.
 */
export function useSSHConfigured(clusterId: string, enabled = true) {
  const query = useQuery({
    queryKey: ["ssh-credentials", clusterId, "configured"],
    queryFn: () =>
      apiClient.get<{ configured: boolean }>(
        apiPath`/api/v1/clusters/${clusterId}/ssh-credentials/configured`,
      ),
    enabled: enabled && !!clusterId,
  });
  return {
    configured: query.data?.configured === true,
    unknown: query.isError,
    // Known to be missing: the read answered no. While it is in flight, or
    // when it (or a refetch, which keeps the last answer) failed, this is false.
    missing: !query.isError && query.data?.configured === false,
  };
}

export function useUpsertSSHCredentials() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({
      clusterId,
      ...body
    }: {
      clusterId: string;
      username: string;
      port: number;
      auth_type: "password" | "key";
      password?: string;
      private_key?: string;
    }) =>
      apiClient.put<SSHCredential>(
        apiPath`/api/v1/clusters/${clusterId}/ssh-credentials`,
        body,
      ),
    // Who was signed in when the save was sent, taken before the request goes
    // out (the app's one answer to "who is signed in" is signedInUserID).
    onMutate: () => ({ owner: signedInUserID() }),
    onSuccess: (data, vars, { owner }) => {
      // Seed the cache so the view-mode form (which hosts the bulk-pin
      // dialog) renders on the next tick instead of flashing the
      // "no credentials" block while the refetch is in flight.
      //
      // Only for the session that sent the save. One that ended while it was
      // in flight already cleared the cache (stores/session-reset.ts), yet
      // TanStack still runs this callback when the answer lands, and a write
      // here would hand the credential record to whoever is signed in by
      // then — who may not hold manage:ssh_credentials, and whose own
      // refetch's 403 would leave it on screen.
      if (owner !== undefined && owner === signedInUserID()) {
        qc.setQueryData(["ssh-credentials", vars.clusterId], data);
      }
      void qc.invalidateQueries({
        queryKey: ["ssh-credentials", vars.clusterId],
      });
    },
  });
}

export function useDeleteSSHCredentials() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ clusterId }: { clusterId: string }) =>
      apiClient.delete(apiPath`/api/v1/clusters/${clusterId}/ssh-credentials`),
    onSuccess: (_data, vars) => {
      void qc.invalidateQueries({
        queryKey: ["ssh-credentials", vars.clusterId],
      });
    },
  });
}

export function useTestSSHConnection() {
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({
      clusterId,
      nodeName,
    }: {
      clusterId: string;
      nodeName: string;
    }) =>
      apiClient.post<SSHTestResponse>(
        apiPath`/api/v1/clusters/${clusterId}/ssh-credentials/test`,
        { node_name: nodeName },
      ),
  });
}

export function useSSHKnownHosts(clusterId: string) {
  return useQuery({
    queryKey: ["ssh-known-hosts", clusterId],
    queryFn: () =>
      apiClient.list<SSHKnownHost>(
        apiPath`/api/v1/clusters/${clusterId}/ssh-known-hosts`,
      ),
    enabled: !!clusterId,
  });
}

export function usePinSSHHostKey() {
  const qc = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({
      clusterId,
      nodeName,
      expectedFingerprint,
    }: {
      clusterId: string;
      nodeName: string;
      expectedFingerprint: string;
    }) =>
      apiClient.post<SSHKnownHost>(
        apiPath`/api/v1/clusters/${clusterId}/ssh-known-hosts`,
        { node_name: nodeName, expected_fingerprint: expectedFingerprint },
      ),
    onSuccess: (_data, vars) => {
      void qc.invalidateQueries({
        queryKey: ["ssh-known-hosts", vars.clusterId],
      });
    },
  });
}

export function useDeleteSSHKnownHost() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ clusterId, id }: { clusterId: string; id: string }) =>
      apiClient.delete(
        apiPath`/api/v1/clusters/${clusterId}/ssh-known-hosts/${id}`,
      ),
    onSuccess: (_data, vars) => {
      void qc.invalidateQueries({
        queryKey: ["ssh-known-hosts", vars.clusterId],
      });
    },
  });
}
