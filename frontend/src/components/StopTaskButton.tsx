import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Square } from "lucide-react";
import { Button } from "@/components/ui/button";
import { ConfirmDeleteDialog } from "@/components/ConfirmDeleteDialog";
import { usePermissions } from "@/hooks/usePermissions";
import { useStopTask } from "@/features/tasks/api/tasks-queries";
import { useStopPBSTask } from "@/features/backup/api/backup-queries";

type StopTaskButtonProps = {
  upid: string;
  /** Whether the task runs now: Stop is offered only then. */
  running: boolean;
} & (
  | { clusterId: string; pbsId?: undefined; canStop?: undefined }
  // A Proxmox Backup Server's task: stopped through the server, and offered to
  // whoever may manage its backups (canStop) rather than manage:task.
  | { pbsId: string; canStop: boolean; clusterId?: undefined }
);

interface StopTarget {
  clusterId: string;
  pbsId: string;
  upid: string;
}

/**
 * Proxmox's task viewer Stop, for a running task and a user holding
 * manage:task. It asks first. Proxmox refuses a task its token did not start,
 * and the failure toast says so.
 */
export function StopTaskButton({
  clusterId,
  pbsId,
  canStop,
  upid,
  running,
}: StopTaskButtonProps) {
  const { t } = useTranslation("common");
  const { hasPermission } = usePermissions();
  const stopTask = useStopTask();
  const stopPBSTask = useStopPBSTask();
  const pending = stopTask.isPending || stopPBSTask.isPending;
  const [target, setTarget] = useState<StopTarget | null>(null);

  const allowed =
    pbsId !== undefined
      ? canStop && pbsId !== ""
      : hasPermission("manage", "task") && !!clusterId;
  if (!running || !allowed || !upid) {
    return null;
  }
  return (
    <>
      <Button
        variant="outline"
        size="sm"
        disabled={pending}
        onClick={(e) => {
          e.stopPropagation();
          setTarget({ clusterId: clusterId ?? "", pbsId: pbsId ?? "", upid });
        }}
      >
        <Square className="mr-1 h-3 w-3" />
        {t("stopTask.stop")}
      </Button>
      <ConfirmDeleteDialog
        target={target}
        onClose={() => {
          setTarget(null);
        }}
        onConfirm={(task) => {
          if (task.pbsId !== "") {
            stopPBSTask.mutate({ pbsId: task.pbsId, upid: task.upid });
          } else {
            stopTask.mutate({ clusterId: task.clusterId, upid: task.upid });
          }
        }}
        title={() => t("stopTask.title")}
        description={() => t("stopTask.description")}
        confirmLabel={t("stopTask.stop")}
      />
    </>
  );
}
