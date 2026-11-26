import { useEffect, useRef } from "react";
import { useQueryClient } from "@tanstack/react-query";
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
import { usePBSTaskStatus } from "../api/pbs-task-queries";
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
  const statusQuery = usePBSTaskStatus(pbsId, upid);
  const task = statusQuery.data;
  const state = task?.status;

  // While the task runs, each status read re-reads its log (usePBSTaskLog's
  // key). Once it ends, every read of the server is redone, once, as Proxmox
  // VE's task dialog does: what the task changed shows there. A task already
  // over at the first read (a dry run, a quick prune) ends there too.
  const queryClient = useQueryClient();
  const previous = useRef<string | undefined>(undefined);
  useEffect(() => {
    const was = previous.current;
    previous.current = state;
    if (was === "running" && state === "running") {
      void queryClient.invalidateQueries({
        queryKey: ["pbs-servers", pbsId, "tasks", upid, "log"],
        exact: true,
      });
    } else if (state === "stopped" && was !== "stopped") {
      void queryClient.invalidateQueries({ queryKey: ["pbs-servers", pbsId] });
    }
  }, [statusQuery.dataUpdatedAt, state, pbsId, upid, queryClient]);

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
      <TaskLogPanel pbsId={pbsId} upid={upid} />
    </div>
  );
}
