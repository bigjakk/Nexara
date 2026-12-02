import { useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { PBSTaskDialog } from "@/features/backup/components/PBSTaskDialog";
import { usePBSServerCan } from "../hooks/usePBSServerCan";
import { refreshAfterDiskTask } from "./pbs-disks-queries";

/**
 * The task a disk action started, shown in PBS's task dialog; the disk and
 * datastore lists are read again once it is closed, by when it has run.
 */
export function useDiskTask(pbsId: string) {
  const queryClient = useQueryClient();
  const can = usePBSServerCan(pbsId);
  const [task, setTask] = useState<{ upid: string; title: string } | null>(
    null,
  );
  const dialog = (
    <PBSTaskDialog
      pbsId={pbsId}
      upid={task?.upid ?? null}
      title={task?.title ?? ""}
      canStop={can.server("manage", "backup")}
      onClose={() => {
        setTask(null);
        refreshAfterDiskTask(queryClient, pbsId);
      }}
    />
  );
  return {
    /** Shows the task PBS just started. */
    follow: (upid: string, title: string) => {
      setTask({ upid, title });
    },
    dialog,
  };
}
