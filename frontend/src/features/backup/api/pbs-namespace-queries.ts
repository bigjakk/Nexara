import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { apiClient } from "@/lib/api-client";
import { apiPath, queryParams } from "@/lib/api-path";
import { errorsHandledLocally } from "@/hooks/useSaveOutcome";

/** One of a datastore's namespaces; `ns` "" is the root. */
export interface PBSNamespace {
  ns: string;
  comment?: string;
}

/**
 * A datastore's namespaces, read live from PBS: the root first, then every
 * namespace below it that the server's token may see, as PBS lists them.
 */
export function usePBSNamespaces(pbsId: string, store: string) {
  return useQuery({
    queryKey: ["pbs-servers", pbsId, "datastores", store, "namespaces"],
    queryFn: () =>
      apiClient.list<PBSNamespace>(
        apiPath`/api/v1/pbs-servers/${pbsId}/datastores/${store}/namespaces`,
      ),
    enabled: pbsId.length > 0 && store.length > 0,
  });
}

interface DatastoreRef {
  pbsId: string;
  store: string;
}

/** After a change to a datastore's content, everything read of its server. */
function useContentChanged() {
  const queryClient = useQueryClient();
  return (_data: unknown, { pbsId }: DatastoreRef) => {
    void queryClient.invalidateQueries({ queryKey: ["pbs-servers", pbsId] });
  };
}

/** PBS's Add Namespace: `name` below `parent` ("" the root). */
export function useCreateNamespace() {
  const onSuccess = useContentChanged();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({
      pbsId,
      store,
      parent,
      name,
    }: DatastoreRef & { parent: string; name: string }) =>
      apiClient.post<{ ns: string }>(
        apiPath`/api/v1/pbs-servers/${pbsId}/datastores/${store}/namespaces`,
        parent === "" ? { name } : { name, parent },
      ),
    onSuccess,
  });
}

/**
 * PBS's Destroy Namespace: `ns` and those below it, and with `deleteGroups`
 * every backup group there too. Never the root, which PBS refuses. Asked from
 * a confirmation that has closed, so a failure is the app's error toast.
 */
export function useDeleteNamespace() {
  const changed = useContentChanged();
  return useMutation({
    mutationFn: ({
      pbsId,
      store,
      ns,
      deleteGroups,
    }: DatastoreRef & { ns: string; deleteGroups: boolean }) =>
      apiClient.delete<{ status: string }>(
        apiPath`/api/v1/pbs-servers/${pbsId}/datastores/${store}/namespaces`,
        { ns, delete_groups: deleteGroups },
      ),
    // PBS's refusal can follow a removal in part, so a failure refreshes too.
    onSettled: (data, _error, variables) => {
      changed(data, variables);
    },
  });
}

/** What PBS's Move Namespace sends; each option left out is PBS's default. */
export interface MoveNamespaceRequest {
  ns: string;
  target_ns: string;
  max_depth?: number;
  merge_groups?: boolean;
  delete_source?: boolean;
}

/** PBS's Move Namespace (4.1.9), a task whose UPID it answers. */
export function useMoveNamespace() {
  const onSuccess = useContentChanged();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({
      pbsId,
      store,
      body,
    }: DatastoreRef & { body: MoveNamespaceRequest }) =>
      apiClient.post<{ upid: string }>(
        apiPath`/api/v1/pbs-servers/${pbsId}/datastores/${store}/namespaces/move`,
        body,
      ),
    onSuccess,
  });
}

/** One backup group of a namespace as PBS lists it (GET …/groups), in PBS's keys. */
export interface PBSGroupListItem {
  "backup-type": string;
  "backup-id": string;
  /** Unix seconds; 0 for a group with no snapshot. */
  "last-backup": number;
  "backup-count": number;
  owner?: string;
  /** The first line of the group's note. */
  comment?: string;
}

/** A backup group: one guest's snapshots in one namespace ("" the root) of a datastore. */
export interface PBSGroupTarget {
  datastore: string;
  ns: string;
  backup_type: string;
  backup_id: string;
}

/** A group as a request names it: its namespace only when it is not the root. */
function groupBody({ ns, backup_type, backup_id }: PBSGroupTarget) {
  return ns === ""
    ? { backup_type, backup_id }
    : { ns, backup_type, backup_id };
}

/**
 * The backup groups of one namespace, read live from PBS, as its Content view
 * lists them: each one's comment, and from PBS 4.1.9 the empty ones too.
 * `ns` null reads nothing.
 */
export function usePBSGroups(pbsId: string, store: string, ns: string | null) {
  return useQuery({
    queryKey: ["pbs-servers", pbsId, "datastores", store, "groups", ns],
    queryFn: () =>
      apiClient.list<PBSGroupListItem>(
        apiPath`/api/v1/pbs-servers/${pbsId}/datastores/${store}/groups?${queryParams({ ns: ns === "" || ns === null ? undefined : ns })}`,
      ),
    enabled: pbsId.length > 0 && store.length > 0 && ns !== null,
  });
}

/**
 * A backup group's whole note. The list's comment is only its first line, so
 * the editor starts from this, read fresh each time it opens.
 */
export function useGroupNotes(pbsId: string, group: PBSGroupTarget) {
  return useQuery({
    queryKey: [
      "pbs-servers",
      pbsId,
      "group-notes",
      group.datastore,
      group.ns,
      group.backup_type,
      group.backup_id,
    ],
    queryFn: () =>
      apiClient.get<{ comment: string }>(
        apiPath`/api/v1/pbs-servers/${pbsId}/datastores/${group.datastore}/groups/notes?${queryParams(groupBody(group))}`,
      ),
    staleTime: 0,
    gcTime: 0,
    enabled: pbsId.length > 0,
  });
}

export function useUpdateGroupNotes() {
  const onSuccess = useContentChanged();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({
      pbsId,
      group,
      comment,
    }: {
      pbsId: string;
      group: PBSGroupTarget;
      comment: string;
    }) =>
      apiClient.put<{ status: string }>(
        apiPath`/api/v1/pbs-servers/${pbsId}/datastores/${group.datastore}/groups/notes`,
        { ...groupBody(group), comment },
      ),
    onSuccess: (data, { pbsId, group }) => {
      onSuccess(data, { pbsId, store: group.datastore });
    },
  });
}

/**
 * Removes a backup group, every snapshot of it; PBS keeps the protected ones
 * and says so. Asked from a confirmation that has closed, so a failure is the
 * app's error toast.
 */
export function useDeleteBackupGroup() {
  const changed = useContentChanged();
  return useMutation({
    mutationFn: ({ pbsId, group }: { pbsId: string; group: PBSGroupTarget }) =>
      apiClient.delete<{ status: string }>(
        apiPath`/api/v1/pbs-servers/${pbsId}/datastores/${group.datastore}/groups`,
        groupBody(group),
      ),
    // PBS's refusal follows a removal of the unprotected snapshots, so a
    // failure refreshes too.
    onSettled: (data, _error, { pbsId, group }) => {
      changed(data, { pbsId, store: group.datastore });
    },
  });
}

/** PBS's Move Group (4.1.9), a task whose UPID it answers. */
export function useMoveBackupGroup() {
  const onSuccess = useContentChanged();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({
      pbsId,
      group,
      targetNS,
      mergeGroup,
    }: {
      pbsId: string;
      group: PBSGroupTarget;
      targetNS: string;
      mergeGroup: boolean;
    }) =>
      apiClient.post<{ upid: string }>(
        apiPath`/api/v1/pbs-servers/${pbsId}/datastores/${group.datastore}/groups/move`,
        {
          ...groupBody(group),
          target_ns: targetNS,
          // Sent only off PBS's default, as its own Move Group sends it.
          ...(mergeGroup ? {} : { merge_group: false }),
        },
      ),
    onSuccess: (data, { pbsId, group }) => {
      onSuccess(data, { pbsId, store: group.datastore });
    },
  });
}

/** What PBS's Verify takes: a namespace, a group of it or one snapshot, and its options. */
export interface VerifyRequest {
  ns?: string;
  backup_type?: string;
  backup_id?: string;
  backup_time?: number;
  ignore_verified?: boolean;
  outdated_after?: number;
  max_depth?: number;
  read_threads?: number;
  verify_threads?: number;
}

/** After a task starts, the server's task list. */
function useTaskStarted() {
  const queryClient = useQueryClient();
  return (_data: unknown, { pbsId }: DatastoreRef) => {
    void queryClient.invalidateQueries({
      queryKey: ["pbs-servers", pbsId, "tasks"],
    });
  };
}

/**
 * PBS's verify of a namespace, a group or one snapshot, a task whose UPID it
 * answers. `errorsShownByCaller`: Verify all's dialog shows a failure and
 * settles it through useSaveOutcome; a row's Verify leaves it to the app's
 * error toast.
 */
export function useStartVerify(errorsShownByCaller = false) {
  const onSuccess = useTaskStarted();
  return useMutation({
    ...(errorsShownByCaller ? errorsHandledLocally : {}),
    mutationFn: ({
      pbsId,
      store,
      body,
    }: DatastoreRef & { body: VerifyRequest }) =>
      apiClient.post<{ upid: string }>(
        apiPath`/api/v1/pbs-servers/${pbsId}/datastores/${store}/verify`,
        body,
      ),
    onSuccess,
  });
}

/** What PBS's Prune All takes; a keep left out is no rule, and none keeps everything. */
export interface PruneAllRequest {
  ns?: string;
  max_depth?: number;
  keep_last?: number;
  keep_hourly?: number;
  keep_daily?: number;
  keep_weekly?: number;
  keep_monthly?: number;
  keep_yearly?: number;
  dry_run?: boolean;
}

/** PBS's Prune All of a namespace, a task whose log is its result. */
export function usePruneAll() {
  const onSuccess = useTaskStarted();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({
      pbsId,
      store,
      body,
    }: DatastoreRef & { body: PruneAllRequest }) =>
      apiClient.post<{ upid: string }>(
        apiPath`/api/v1/pbs-servers/${pbsId}/datastores/${store}/prune-datastore`,
        body,
      ),
    onSuccess,
  });
}
