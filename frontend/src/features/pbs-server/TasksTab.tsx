import { useSearchParams } from "react-router-dom";
import { usePBSDatastoreStatus } from "@/features/backup/api/backup-queries";
import { PBSTaskTable } from "@/features/backup/components/PBSTaskTable";
import { usePBSServerCan } from "./hooks/usePBSServerCan";

const RESULTS = ["ok", "warning", "error", "unknown"];

/**
 * The server's own task log: Backup's Tasks tab, on the server's page. A link
 * from the Dashboard's Task Summary opens it on one type and result
 * (?type=&result=&since=).
 */
export function TasksTab({ pbsId }: { pbsId: string }) {
  const can = usePBSServerCan(pbsId);
  const { data } = usePBSDatastoreStatus(pbsId);
  const [params] = useSearchParams();
  const type = params.get("type") ?? undefined;
  const result = params.get("result") ?? undefined;
  const since = Number(params.get("since"));
  return (
    <PBSTaskTable
      pbsId={pbsId}
      datastores={(data ?? []).map((ds) => ds.store)}
      canManage={can.server("manage", "backup")}
      initialFilters={{
        typefilter: type,
        statusfilter:
          result !== undefined && RESULTS.includes(result) ? result : undefined,
        since: Number.isInteger(since) && since > 0 ? since : undefined,
      }}
    />
  );
}
