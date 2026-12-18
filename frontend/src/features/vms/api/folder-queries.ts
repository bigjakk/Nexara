import { useCallback } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { isOkExit } from "@/components/layout/task-status";
import { apiClient, sessionScope } from "@/lib/api-client";
import { describeError } from "@/lib/api-error";
import { apiPath } from "@/lib/api-path";
import { retryUnlessClientError } from "@/lib/query-client";
import { errorsHandledLocally } from "@/hooks/useSaveOutcome";
import type { VMFolder, VMFolderListResponse, VMResponse } from "@/types/api";
import type { TaskStatusResponse } from "../types/vm";

const FOLDER_LIST_KEY = (clusterId: string) =>
  ["clusters", clusterId, "vm-folders"] as const;

export function useVMFolders(clusterId: string) {
  return useQuery({
    queryKey: FOLDER_LIST_KEY(clusterId),
    queryFn: () =>
      apiClient.get<VMFolderListResponse>(
        apiPath`/api/v1/clusters/${clusterId}/vm-folders`,
      ),
    enabled: clusterId.length > 0,
    staleTime: 15_000,
  });
}

interface CreateFolderParams {
  clusterId: string;
  name: string;
  parent_id: string | null;
}

export function useCreateVMFolder() {
  const qc = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({ clusterId, name, parent_id }: CreateFolderParams) =>
      apiClient.post<VMFolder>(
        apiPath`/api/v1/clusters/${clusterId}/vm-folders`,
        {
          name,
          parent_id,
        },
      ),
    onSuccess: (_data, vars) => {
      void qc.invalidateQueries({ queryKey: FOLDER_LIST_KEY(vars.clusterId) });
    },
  });
}

interface UpdateFolderParams {
  clusterId: string;
  folderId: string;
  name?: string;
  parent_id?: string | null;
}

export function useUpdateVMFolder() {
  const qc = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({
      clusterId,
      folderId,
      name,
      parent_id,
    }: UpdateFolderParams) => {
      const body: Record<string, unknown> = {};
      if (name !== undefined) body["name"] = name;
      if (parent_id !== undefined) body["parent_id"] = parent_id;
      return apiClient.patch<VMFolder>(
        apiPath`/api/v1/clusters/${clusterId}/vm-folders/${folderId}`,
        body,
      );
    },
    onSuccess: (_data, vars) => {
      void qc.invalidateQueries({ queryKey: FOLDER_LIST_KEY(vars.clusterId) });
    },
  });
}

interface DeleteFolderParams {
  clusterId: string;
  folderId: string;
}

export function useDeleteVMFolder() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ clusterId, folderId }: DeleteFolderParams) =>
      apiClient.delete<null>(
        apiPath`/api/v1/clusters/${clusterId}/vm-folders/${folderId}`,
      ),
    onSuccess: (_data, vars) => {
      void qc.invalidateQueries({ queryKey: FOLDER_LIST_KEY(vars.clusterId) });
    },
  });
}

interface AssignVMParams {
  clusterId: string;
  vmId: string;
  folder_id: string | null;
}

/**
 * `errorsShownByCaller`: the caller shows a failure itself (settled through
 * useSaveOutcome, or in a toast of its own), so the app's error toast stays
 * out of it. Left false, the toast reports it.
 */
export function useAssignVMToFolder(errorsShownByCaller = false) {
  const qc = useQueryClient();
  return useMutation({
    ...(errorsShownByCaller ? errorsHandledLocally : {}),
    mutationFn: ({ clusterId, vmId, folder_id }: AssignVMParams) =>
      apiClient.put<null>(
        apiPath`/api/v1/clusters/${clusterId}/vms/${vmId}/folder`,
        {
          folder_id,
        },
      ),
    onSuccess: (_data, vars) => {
      void qc.invalidateQueries({ queryKey: FOLDER_LIST_KEY(vars.clusterId) });
    },
  });
}

/** How often a new guest's create task, and then the guest, are looked at. */
export const NEW_GUEST_LOOK_MS = 3_000;
/** Half an hour for the create task, then half a minute for the collector. */
const TASK_LOOKS = 600;
const GUEST_LOOKS = 10;

/**
 * Files a guest that a create dialog opened from a folder's menu is making into
 * that folder, whether or not the dialog is still open. It waits for the create
 * task to succeed (a failed one is the task's own news), then for the guest's
 * inventory row, which the folder API names it by and the collector adds within
 * a resource sync (5 s), and files it. A guest it could not file is reported in
 * a toast naming it and the folder.
 */
export function useFileNewGuest(): (
  clusterId: string,
  upid: string,
  vmid: number,
  folder: Pick<VMFolder, "id" | "name">,
) => void {
  const { mutateAsync } = useAssignVMToFolder(true);
  return useCallback(
    (clusterId, upid, vmid, folder) => {
      const ended = sessionScope();
      const pause = () =>
        new Promise((resolve) => setTimeout(resolve, NEW_GUEST_LOOK_MS));
      const failed = (guest: string, error: unknown) => {
        toast.error(
          `Filing ${guest} into ${folder.name} failed: ${describeError(error) || "the request did not get through."}`,
        );
      };
      // A refusal (a role without view:task, say) answers the same every time.
      const refused = (error: unknown) =>
        error instanceof Error && !retryUnlessClientError(0, error);
      void (async () => {
        let created = false;
        for (let look = 0; look < TASK_LOOKS && !created; look++) {
          if (look > 0) await pause();
          if (ended()) return;
          let task: TaskStatusResponse | undefined;
          try {
            task = await apiClient.get<TaskStatusResponse>(
              apiPath`/api/v1/clusters/${clusterId}/tasks/${upid}`,
            );
          } catch (error) {
            if (ended()) return;
            if (refused(error)) {
              failed(`guest ${String(vmid)}`, error);
              return;
            }
          }
          if (ended()) return;
          if (task?.status !== "stopped") continue;
          if (!isOkExit(task.exit_status)) return;
          created = true;
        }
        let listError: unknown = null;
        for (let look = 0; created && look < GUEST_LOOKS; look++) {
          if (look > 0) await pause();
          if (ended()) return;
          let guests: VMResponse[] = [];
          try {
            guests = await apiClient.list<VMResponse>(
              apiPath`/api/v1/clusters/${clusterId}/vms`,
            );
            listError = null;
          } catch (error) {
            listError = error;
          }
          if (ended()) return;
          if (refused(listError)) break;
          const guest = guests.find((g) => g.vmid === vmid);
          if (guest === undefined) continue;
          try {
            await mutateAsync({
              clusterId,
              vmId: guest.id,
              folder_id: folder.id,
            });
          } catch (error) {
            if (!ended()) failed(guest.name || `guest ${String(vmid)}`, error);
          }
          return;
        }
        if (listError !== null) {
          failed(`guest ${String(vmid)}`, listError);
          return;
        }
        toast.warning(
          `Guest ${String(vmid)} did not show up in time to be filed into ${folder.name}. Move it there from Discovered.`,
        );
      })();
    },
    [mutateAsync],
  );
}
