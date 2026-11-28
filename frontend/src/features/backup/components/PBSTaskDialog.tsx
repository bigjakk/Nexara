import { useTranslation } from "react-i18next";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Button } from "@/components/ui/button";
import { DateTime } from "@/components/DateTime";
import { DetailField } from "@/components/DetailField";
import { DefGrid } from "@/components/page/Panel";
import { StopTaskButton } from "@/components/StopTaskButton";
import { useFollowPBSTask } from "../api/pbs-task-queries";
import { TaskLogPanel } from "./PBSTaskTable";
import { RunState, StateText } from "./StateText";

interface PBSTaskDialogProps {
  pbsId: string;
  /** The task shown; null keeps the dialog closed. */
  upid: string | null;
  /** What the task does, for the title: "Garbage collection on datastore01". */
  title: string;
  /** manage:backup on the server's scope, which stopping the task takes. */
  canStop: boolean;
  onClose: () => void;
}

/**
 * One PBS task's status and log, as PBS's task viewer shows them
 * (widget-toolkit window/TaskViewer.js), read again while it runs.
 */
export function PBSTaskDialog({
  pbsId,
  upid,
  title,
  canStop,
  onClose,
}: PBSTaskDialogProps) {
  const { t } = useTranslation("backup");
  return (
    <Dialog
      open={upid !== null}
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DialogContent className="max-w-2xl">
        <DialogHeader>
          <DialogTitle>{title}</DialogTitle>
          <DialogDescription className="break-all font-mono text-xs">
            {upid}
          </DialogDescription>
        </DialogHeader>
        {upid !== null && (
          <PBSTaskView pbsId={pbsId} upid={upid} canStop={canStop} />
        )}
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>
            {t("common:close")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function PBSTaskView({
  pbsId,
  upid,
  canStop,
}: {
  pbsId: string;
  upid: string;
  canStop: boolean;
}) {
  const { t } = useTranslation("backup");
  // A dry run or a quick prune may be over at the first read: it ends there.
  const statusQuery = useFollowPBSTask(pbsId, upid);
  const task = statusQuery.data;
  const state = task?.status;

  return (
    <div className="min-w-0 space-y-3">
      <DefGrid>
        <DetailField label={t("common:status")}>
          {statusQuery.isError ? (
            <span className="text-muted-foreground">
              {t("pbsTaskDialog.statusFailed")}
            </span>
          ) : state === "running" ? (
            <StateText tone="running">{t("common:running")}</StateText>
          ) : task ? (
            <RunState state={task.exitstatus ?? ""} />
          ) : (
            "-"
          )}
        </DetailField>
        <DetailField label={t("pbsTaskDialog.started")}>
          {task ? <DateTime value={task.starttime * 1000} /> : "-"}
        </DetailField>
        <DetailField label={t("pbsTaskDialog.ended")}>
          {task?.endtime ? <DateTime value={task.endtime * 1000} /> : "-"}
        </DetailField>
      </DefGrid>
      <StopTaskButton
        pbsId={pbsId}
        canStop={canStop}
        upid={upid}
        running={state === "running"}
      />
      <TaskLogPanel pbsId={pbsId} upid={upid} stopped={state === "stopped"} />
    </div>
  );
}
