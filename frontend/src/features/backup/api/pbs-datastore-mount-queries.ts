import { useMutation } from "@tanstack/react-query";
import { apiClient } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";
import type { DatastoreTask } from "./pbs-datastore-admin-queries";

/** Mount or unmount a removable datastore (PBS 3.2.12): a task. A failure is the app's toast. */
export function usePBSDatastoreDevice(
  pbsId: string,
  verb: "mount" | "unmount",
) {
  return useMutation({
    mutationFn: (store: string) =>
      apiClient.post<DatastoreTask>(
        apiPath`/api/v1/pbs-servers/${pbsId}/datastores/${store}/${verb}`,
      ),
  });
}
