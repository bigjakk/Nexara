import { useQuery } from "@tanstack/react-query";
import { apiClient } from "@/lib/api-client";
import { apiPath, queryParams } from "@/lib/api-path";
import type { PBSGroupSnapshot, PBSSnapshot } from "../types/backup";

/** The backup group a snapshot belongs to: its guest, in its namespace. */
type SnapshotGroup = Pick<
  PBSSnapshot,
  "datastore" | "ns" | "backup_type" | "backup_id"
>;

/**
 * A backup group's snapshots read live from PBS, with each one's files and
 * key fingerprint, which Nexara's collected snapshots do not keep. Its key
 * sits under the group list's, so what invalidates that reads these again.
 */
export function usePBSGroupSnapshots(pbsId: string, group: SnapshotGroup) {
  return useQuery({
    queryKey: [
      "pbs-servers",
      pbsId,
      "datastores",
      group.datastore,
      "groups",
      group.ns,
      group.backup_type,
      group.backup_id,
      "snapshots",
    ],
    queryFn: () =>
      apiClient.list<PBSGroupSnapshot>(
        apiPath`/api/v1/pbs-servers/${pbsId}/datastores/${group.datastore}/groups/snapshots?${queryParams(
          {
            ns: group.ns === "" ? undefined : group.ns,
            backup_type: group.backup_type,
            backup_id: group.backup_id,
          },
        )}`,
      ),
    enabled: pbsId.length > 0,
  });
}
