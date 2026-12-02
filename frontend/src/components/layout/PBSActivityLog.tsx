import { useFollowPBSTask } from "@/features/backup/api/pbs-task-queries";
import { TaskLogPanel } from "@/features/backup/components/PBSTaskTable";
import { usePBSServerCan } from "@/features/pbs-server/hooks/usePBSServerCan";
import { StopTaskButton } from "@/components/StopTaskButton";

/**
 * An Activity row's PBS task log: the server's own log, followed while the
 * task runs as PBS's task viewer follows it, so it grows until it ends, with
 * Stop for whoever may manage the server's backups.
 */
export function PBSActivityLog({
  pbsId,
  upid,
  running,
}: {
  pbsId: string;
  upid: string;
  running: boolean;
}) {
  useFollowPBSTask(pbsId, upid, running);
  const can = usePBSServerCan(pbsId);
  return (
    <>
      <div className="mt-2.5 empty:hidden">
        <StopTaskButton
          pbsId={pbsId}
          canStop={can.server("manage", "backup")}
          upid={upid}
          running={running}
        />
      </div>
      <TaskLogPanel pbsId={pbsId} upid={upid} stopped={!running} />
    </>
  );
}
