import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Square } from "lucide-react";
import { Button } from "@/components/ui/button";
import { ConfirmDeleteDialog } from "@/components/ConfirmDeleteDialog";
import { usePermissions } from "@/hooks/usePermissions";
import { useStopTask } from "@/features/tasks/api/tasks-queries";

interface StopTaskButtonProps {
  clusterId: string;
  upid: string;
  /** Whether the task runs now: Stop is offered only then. */
  running: boolean;
}

interface StopTarget {
  clusterId: string;
  upid: string;
}

/**
 * Proxmox's task viewer Stop, for a running task and a user holding
 * manage:task. It asks first. Proxmox refuses a task its token did not start,
 * and the failure toast says so.
 */
export function StopTaskButton({
  clusterId,
  upid,
  running,
}: StopTaskButtonProps) {
  const { t } = useTranslation("common");
  const { hasPermission } = usePermissions();
  const stopTask = useStopTask();
  const [target, setTarget] = useState<StopTarget | null>(null);

  if (!running || !hasPermission("manage", "task") || !clusterId || !upid) {
    return null;
  }
  return (
    <>
      <Button
        variant="outline"
        size="sm"
        disabled={stopTask.isPending}
        onClick={(e) => {
          e.stopPropagation();
          setTarget({ clusterId, upid });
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
          stopTask.mutate(task);
        }}
        title={() => t("stopTask.title")}
        description={() => t("stopTask.description")}
        confirmLabel={t("stopTask.stop")}
      />
    </>
  );
}
