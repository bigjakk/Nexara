import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Download, FileText, Pencil, Play, Trash2, Upload } from "lucide-react";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { Button } from "@/components/ui/button";
import { ConfirmDeleteDialog } from "@/components/ConfirmDeleteDialog";
import { DateTime } from "@/components/DateTime";
import { Panel } from "@/components/page/Panel";
import { useRunSyncJob } from "../api/backup-queries";
import { useDeleteSyncJob } from "../api/pbs-sync-queries";
import { nsLabel } from "../lib/pbs-namespace";
import { PBS_FEATURES, pbsOffers, usePBSVersion } from "../lib/pbs-version";
import { syncJobColumns } from "../lib/sync-job";
import type { PBSSyncJob } from "../types/backup";
import { PBSTaskDialog } from "./PBSTaskDialog";
import { RunState } from "./StateText";
import { SyncJobDialog, type SyncJobTarget } from "./SyncJobDialog";
import { LastRunDuration } from "./VerifyJobTable";

function formatUnixTime(ts: number) {
  return <DateTime value={ts ? ts * 1000 : null} fallback="-" />;
}

/** The columns that fold below lg. */
const FOLD = "hidden lg:table-cell";

interface SyncJobTableProps {
  jobs: PBSSyncJob[];
  pbsId: string;
  /** Running a job takes manage:backup on the server's scope. */
  canRun: boolean;
  /** manage:backup on the server's scope: add and edit a job. */
  canManage: boolean;
  /** delete:backup on the server's scope: remove a job. */
  canDelete: boolean;
}

/**
 * A PBS server's sync jobs, as PBS's Sync Jobs view lists them
 * (www/config/SyncView.js), from the collected jobs: add a pull or a push job,
 * edit or remove one, show its last run's log, run it now.
 */
export function SyncJobTable({
  jobs,
  pbsId,
  canRun,
  canManage,
  canDelete,
}: SyncJobTableProps) {
  const { t } = useTranslation("backup");
  const version = usePBSVersion(pbsId);
  const runMutation = useRunSyncJob();
  const deleteMutation = useDeleteSyncJob();
  const [editing, setEditing] = useState<SyncJobTarget | null>(null);
  const [removing, setRemoving] = useState<PBSSyncJob | null>(null);
  const [task, setTask] = useState<{ upid: string; jobId: string } | null>(
    null,
  );
  // A viewer may still open a job's last log; with none of them, no column.
  const anyRowAction =
    canRun || canManage || canDelete || jobs.some((j) => j.last_run_upid);

  const actions = canManage ? (
    <>
      <Button
        variant="outline"
        size="sm"
        className="gap-1.5"
        onClick={() => {
          setEditing({ direction: "pull" });
        }}
      >
        <Download className="h-3.5 w-3.5" />
        {t("syncJobs.addPull")}
      </Button>
      {pbsOffers(version, PBS_FEATURES.SYNC_PUSH) && (
        <Button
          variant="outline"
          size="sm"
          className="gap-1.5"
          onClick={() => {
            setEditing({ direction: "push" });
          }}
        >
          <Upload className="h-3.5 w-3.5" />
          {t("syncJobs.addPush")}
        </Button>
      )}
    </>
  ) : undefined;

  return (
    <>
      <Panel flush actions={actions}>
        {jobs.length === 0 ? (
          <p className="py-6 text-center text-sm text-muted-foreground">
            {t("noSyncJobs")}
          </p>
        ) : (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t("syncJobs.columns.id")}</TableHead>
                <TableHead className={FOLD}>
                  {t("syncJobs.columns.direction")}
                </TableHead>
                <TableHead>{t("syncJobs.columns.store")}</TableHead>
                <TableHead className={FOLD}>
                  {t("syncJobs.columns.ns")}
                </TableHead>
                <TableHead>{t("syncJobs.columns.remote")}</TableHead>
                <TableHead>{t("syncJobs.columns.remoteStore")}</TableHead>
                <TableHead className={FOLD}>
                  {t("syncJobs.columns.remoteNs")}
                </TableHead>
                <TableHead className={FOLD}>
                  {t("syncJobs.columns.maxDepth")}
                </TableHead>
                <TableHead className={FOLD}>
                  {t("syncJobs.columns.owner")}
                </TableHead>
                <TableHead className={FOLD}>
                  {t("syncJobs.columns.groups")}
                </TableHead>
                <TableHead className={FOLD}>
                  {t("syncJobs.columns.transferLast")}
                </TableHead>
                <TableHead>{t("syncJobs.columns.schedule")}</TableHead>
                <TableHead>{t("syncJobs.columns.lastSync")}</TableHead>
                <TableHead>{t("syncJobs.columns.duration")}</TableHead>
                <TableHead>{t("syncJobs.columns.status")}</TableHead>
                <TableHead>{t("syncJobs.columns.nextRun")}</TableHead>
                <TableHead>{t("syncJobs.columns.comment")}</TableHead>
                {anyRowAction && (
                  <TableHead className="w-12">
                    <span className="sr-only">
                      {t("syncJobs.columns.actions")}
                    </span>
                  </TableHead>
                )}
              </TableRow>
            </TableHeader>
            <TableBody>
              {jobs.map((job) => {
                const cols = syncJobColumns(job);
                const id = job.job_id;
                // Its runs delete backups (remove-vanished): delete:backup's.
                const removesWithout = cols.removeVanished && !canDelete;
                return (
                  <TableRow key={id}>
                    <TableCell className="font-mono font-medium">
                      {id}
                    </TableCell>
                    <TableCell className={FOLD}>
                      {cols.direction === undefined
                        ? "-"
                        : t(`syncJobs.${cols.direction}`)}
                    </TableCell>
                    <TableCell>{job.store}</TableCell>
                    <TableCell className={FOLD}>{nsLabel(cols.ns)}</TableCell>
                    <TableCell>{job.remote || t("syncJobs.local")}</TableCell>
                    <TableCell>{job.remote_store || "-"}</TableCell>
                    <TableCell className={FOLD}>
                      {nsLabel(cols.remoteNs)}
                    </TableCell>
                    <TableCell className={FOLD}>
                      {cols.maxDepth ?? t("syncJobs.full")}
                    </TableCell>
                    <TableCell className={FOLD}>{cols.owner || "-"}</TableCell>
                    <TableCell className={FOLD}>
                      {cols.groupFilter.length > 0
                        ? cols.groupFilter.join(", ")
                        : t("syncJobs.allGroups")}
                    </TableCell>
                    <TableCell className={FOLD}>
                      {cols.transferLast ?? "-"}
                    </TableCell>
                    <TableCell>{job.schedule || "-"}</TableCell>
                    <TableCell className="whitespace-nowrap">
                      {formatUnixTime(job.last_run_endtime)}
                    </TableCell>
                    <TableCell className="whitespace-nowrap tabular-nums">
                      <LastRunDuration
                        endtime={job.last_run_endtime}
                        upid={job.last_run_upid}
                      />
                    </TableCell>
                    <TableCell>
                      <RunState state={job.last_run_state} />
                    </TableCell>
                    <TableCell className="whitespace-nowrap">
                      {formatUnixTime(job.next_run)}
                    </TableCell>
                    <TableCell>{job.comment || "-"}</TableCell>
                    {anyRowAction && (
                      <TableCell>
                        <div className="flex items-center justify-end gap-0.5">
                          {job.last_run_upid && (
                            <Button
                              aria-label={t("syncJobs.showLog", { id })}
                              title={t("syncJobs.showLog", { id })}
                              variant="ghost"
                              size="sm"
                              onClick={() => {
                                setTask({ upid: job.last_run_upid, jobId: id });
                              }}
                            >
                              <FileText className="h-4 w-4" />
                            </Button>
                          )}
                          {canRun && (
                            <span
                              title={
                                removesWithout
                                  ? t("syncJobs.runNeedsDelete")
                                  : undefined
                              }
                            >
                              <Button
                                aria-label={t("syncJobs.runNow", { id })}
                                title={
                                  removesWithout
                                    ? undefined
                                    : t("syncJobs.runNow", { id })
                                }
                                variant="ghost"
                                size="sm"
                                disabled={
                                  runMutation.isPending || removesWithout
                                }
                                onClick={() => {
                                  runMutation.mutate(
                                    { pbsId, jobId: id },
                                    {
                                      onSuccess: (started) => {
                                        setTask({
                                          upid: started.upid,
                                          jobId: id,
                                        });
                                      },
                                    },
                                  );
                                }}
                              >
                                <Play className="h-4 w-4" />
                              </Button>
                            </span>
                          )}
                          {canManage && (
                            <Button
                              aria-label={t("syncJobs.edit", { id })}
                              title={t("syncJobs.edit", { id })}
                              variant="ghost"
                              size="sm"
                              onClick={() => {
                                setEditing({
                                  jobId: id,
                                  direction: cols.direction ?? "pull",
                                });
                              }}
                            >
                              <Pencil className="h-4 w-4" />
                            </Button>
                          )}
                          {canDelete && (
                            <Button
                              aria-label={t("syncJobs.remove", { id })}
                              title={t("syncJobs.remove", { id })}
                              variant="ghost"
                              size="sm"
                              disabled={deleteMutation.isPending}
                              onClick={() => {
                                setRemoving(job);
                              }}
                            >
                              <Trash2 className="h-4 w-4 text-destructive" />
                            </Button>
                          )}
                        </div>
                      </TableCell>
                    )}
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
        )}
      </Panel>
      {editing && (
        <SyncJobDialog
          key={editing.jobId ?? `new-${editing.direction}`}
          pbsId={pbsId}
          target={editing}
          canDelete={canDelete}
          onClose={() => {
            setEditing(null);
          }}
        />
      )}
      <ConfirmDeleteDialog
        target={removing}
        onClose={() => {
          setRemoving(null);
        }}
        onConfirm={(job) => {
          deleteMutation.mutate({ pbsId, jobId: job.job_id });
        }}
        title={(job) => t("syncJobs.removeTitle", { id: job.job_id })}
        description={() => t("syncJobs.removeDescription")}
        confirmLabel={t("syncJobs.removeConfirm")}
      />
      <PBSTaskDialog
        pbsId={pbsId}
        upid={task?.upid ?? null}
        title={t("syncJobs.taskTitle", { id: task?.jobId ?? "" })}
        canStop={canRun}
        onClose={() => {
          setTask(null);
        }}
      />
    </>
  );
}
