import { useState } from "react";
import { useTranslation } from "react-i18next";
import { FileText, Pencil, Play, Plus, Trash2 } from "lucide-react";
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
import { useRunVerifyJob } from "../api/backup-queries";
import { useDeleteVerifyJob } from "../api/pbs-job-queries";
import { nsLabel } from "../lib/pbs-namespace";
import { formatRunDuration } from "@/lib/format";
import { lastRunSeconds } from "../lib/verify-job";
import type { PBSVerifyJob } from "../types/backup";
import type { PBSVerifyJobConfig } from "../types/pbs-jobs";
import { PBSTaskDialog } from "./PBSTaskDialog";
import { RunState } from "./StateText";
import { VerifyJobDialog } from "./VerifyJobDialog";

interface VerifyJobTableProps {
  jobs: PBSVerifyJob[];
  pbsId: string;
  /** Running a job takes manage:backup on the server's scope. */
  canRun: boolean;
  /** manage:backup on the server's scope: add and edit a job. */
  canManage: boolean;
  /** delete:backup on the server's scope: remove a job. */
  canDelete: boolean;
}

// The columns that fold away on a narrow screen.
const WIDE = "hidden lg:table-cell";
const MID = "hidden md:table-cell";

/** When a job runs next, as PBS's job views show it: "Pending" once that time has passed. */
export function NextRun({ at }: { at: number | undefined }) {
  const { t } = useTranslation("backup");
  if (!at) return <>-</>;
  if (at * 1000 < Date.now()) return <>{t("verifyJobs.pending")}</>;
  return <DateTime value={at * 1000} />;
}

/** How long a job's last run took, or "-" before one. */
export function LastRunDuration({
  endtime,
  upid,
}: {
  endtime: number | undefined;
  upid: string | undefined;
}) {
  const seconds = lastRunSeconds(endtime, upid);
  return <>{seconds === undefined ? "-" : formatRunDuration(seconds)}</>;
}

/**
 * A PBS server's verify jobs, with PBS's VerifyView columns and actions
 * (www/config/VerifyView.js): Add, Edit, Remove, Show Log and Run now.
 */
export function VerifyJobTable({
  jobs,
  pbsId,
  canRun,
  canManage,
  canDelete,
}: VerifyJobTableProps) {
  const { t } = useTranslation("backup");
  const runMutation = useRunVerifyJob();
  const deleteMutation = useDeleteVerifyJob();
  // undefined: closed; null: Add; a job id: its Edit.
  const [editing, setEditing] = useState<string | null | undefined>(undefined);
  const [removing, setRemoving] = useState<PBSVerifyJob | null>(null);
  const [task, setTask] = useState<{ upid: string; title: string } | null>(
    null,
  );
  // A viewer may still open a job's last log; with none of them, no column.
  const anyRowAction =
    canRun || canManage || canDelete || jobs.some((j) => j.last_run_upid);

  const addButton = canManage ? (
    <Button
      variant="outline"
      size="sm"
      className="gap-1.5"
      onClick={() => {
        setEditing(null);
      }}
    >
      <Plus className="h-3.5 w-3.5" />
      {t("verifyJobs.add")}
    </Button>
  ) : undefined;

  return (
    <>
      <Panel flush actions={addButton}>
        {jobs.length === 0 ? (
          <p className="py-6 text-center text-sm text-muted-foreground">
            {t("verifyJobs.empty")}
          </p>
        ) : (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t("verifyJobs.jobId")}</TableHead>
                <TableHead>{t("verifyJobs.datastore")}</TableHead>
                <TableHead className={WIDE}>
                  {t("verifyJobs.namespace")}
                </TableHead>
                <TableHead className={WIDE}>
                  {t("verifyJobs.maxDepth")}
                </TableHead>
                <TableHead className={WIDE}>
                  {t("verifyJobs.skipVerified")}
                </TableHead>
                <TableHead className={WIDE}>
                  {t("verifyJobs.reverifyAfter")}
                </TableHead>
                <TableHead>{t("verifyJobs.schedule")}</TableHead>
                <TableHead className={MID}>
                  {t("verifyJobs.lastVerification")}
                </TableHead>
                <TableHead className={WIDE}>
                  {t("verifyJobs.duration")}
                </TableHead>
                <TableHead>{t("common:status")}</TableHead>
                <TableHead className={MID}>{t("verifyJobs.nextRun")}</TableHead>
                <TableHead className={WIDE}>
                  {t("verifyJobs.comment")}
                </TableHead>
                {anyRowAction && (
                  <TableHead className="w-32">
                    <span className="sr-only">{t("common:actions")}</span>
                  </TableHead>
                )}
              </TableRow>
            </TableHeader>
            <TableBody>
              {jobs.map((job) => {
                // A row no PBS pass has read whole yet has no options to show.
                const read = Object.keys(job.config).length > 0;
                const cfg = job.config as Partial<PBSVerifyJobConfig>;
                const outdated = cfg["outdated-after"];
                const taskTitle = t("verifyJobs.taskTitle", { id: job.job_id });
                return (
                  <TableRow key={job.job_id}>
                    <TableCell className="font-mono font-medium">
                      {job.job_id}
                    </TableCell>
                    <TableCell>{job.store}</TableCell>
                    <TableCell className={WIDE}>
                      {read ? nsLabel(cfg.ns ?? "") : "-"}
                    </TableCell>
                    <TableCell className={WIDE}>
                      {read ? (cfg["max-depth"] ?? t("verifyJobs.full")) : "-"}
                    </TableCell>
                    <TableCell className={WIDE}>
                      {!read
                        ? "-"
                        : (cfg["ignore-verified"] ?? true)
                          ? t("common:yes")
                          : t("common:no")}
                    </TableCell>
                    <TableCell className={WIDE}>
                      {!read
                        ? "-"
                        : outdated
                          ? t("verifyJobs.days", { count: outdated })
                          : t("verifyJobs.never")}
                    </TableCell>
                    <TableCell className="font-mono text-xs">
                      {job.schedule || "-"}
                    </TableCell>
                    <TableCell className={`${MID} whitespace-nowrap`}>
                      <DateTime
                        value={
                          job.last_run_endtime
                            ? job.last_run_endtime * 1000
                            : null
                        }
                        fallback="-"
                      />
                    </TableCell>
                    <TableCell className={WIDE}>
                      <LastRunDuration
                        endtime={job.last_run_endtime}
                        upid={job.last_run_upid}
                      />
                    </TableCell>
                    <TableCell>
                      <RunState state={job.last_run_state} />
                    </TableCell>
                    <TableCell className={`${MID} whitespace-nowrap`}>
                      <NextRun at={job.next_run} />
                    </TableCell>
                    <TableCell className={WIDE}>{job.comment || "-"}</TableCell>
                    {anyRowAction && (
                      <TableCell>
                        <div className="flex items-center justify-end gap-0.5">
                          {job.last_run_upid && (
                            <Button
                              aria-label={t("verifyJobs.logLabel", {
                                id: job.job_id,
                              })}
                              title={t("verifyJobs.showLog")}
                              variant="ghost"
                              size="sm"
                              onClick={() => {
                                setTask({
                                  upid: job.last_run_upid,
                                  title: taskTitle,
                                });
                              }}
                            >
                              <FileText className="h-4 w-4" />
                            </Button>
                          )}
                          {canRun && (
                            <Button
                              aria-label={t("verifyJobs.runLabel", {
                                id: job.job_id,
                              })}
                              title={t("verifyJobs.runNow")}
                              variant="ghost"
                              size="sm"
                              disabled={runMutation.isPending}
                              onClick={() => {
                                runMutation.mutate(
                                  { pbsId, jobId: job.job_id },
                                  {
                                    onSuccess: ({ upid }) => {
                                      setTask({ upid, title: taskTitle });
                                    },
                                  },
                                );
                              }}
                            >
                              <Play className="h-4 w-4" />
                            </Button>
                          )}
                          {canManage && (
                            <Button
                              aria-label={t("verifyJobs.editTitle", {
                                id: job.job_id,
                              })}
                              title={t("common:edit")}
                              variant="ghost"
                              size="sm"
                              onClick={() => {
                                setEditing(job.job_id);
                              }}
                            >
                              <Pencil className="h-4 w-4" />
                            </Button>
                          )}
                          {canDelete && (
                            <Button
                              aria-label={t("verifyJobs.removeLabel", {
                                id: job.job_id,
                              })}
                              title={t("common:remove")}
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

      {editing !== undefined && (
        <VerifyJobDialog
          key={editing ?? ""}
          pbsId={pbsId}
          jobId={editing}
          onClose={() => {
            setEditing(undefined);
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
        title={(job) => t("verifyJobs.removeTitle", { id: job.job_id })}
        description={() => t("verifyJobs.removeDescription")}
        confirmLabel={t("common:remove")}
      />
      <PBSTaskDialog
        pbsId={pbsId}
        upid={task?.upid ?? null}
        title={task?.title ?? ""}
        canStop={canRun}
        onClose={() => {
          setTask(null);
        }}
      />
    </>
  );
}
