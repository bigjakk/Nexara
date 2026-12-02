import { usePBSDatastoreStatus } from "@/features/backup/api/backup-queries";
import { PBSTaskTable } from "@/features/backup/components/PBSTaskTable";
import { usePBSServerCan } from "./hooks/usePBSServerCan";

/** The server's own task log: Backup's Tasks tab, on the server's page. */
export function TasksTab({ pbsId }: { pbsId: string }) {
  const can = usePBSServerCan(pbsId);
  const { data } = usePBSDatastoreStatus(pbsId);
  return (
    <PBSTaskTable
      pbsId={pbsId}
      datastores={(data ?? []).map((ds) => ds.store)}
      canManage={can.server("manage", "backup")}
    />
  );
}
