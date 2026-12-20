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
import { useDeletePruneJob, useRunPruneJob } from "../api/pbs-job-queries";
import { nsLabel } from "../lib/pbs-namespace";
import { PBS_FEATURES, pbsOffers, usePBSVersion } from "../lib/pbs-version";
import { keepSummary, pruneJobScope } from "../lib/prune-job";
import type { PBSPruneJob } from "../types/backup";
import { PBSTaskDialog } from "./PBSTaskDialog";
import { PruneJobDialog } from "./PruneJobDialog";
import { RunState } from "./StateText";
import { LastRunDuration, NextRun } from "./VerifyJobTable";

interface PruneJobTableProps {
  jobs: PBSPruneJob[];
  pbsId: string;
  /** The live read of the jobs failed. */
  failed: boolean;
  /**
   * delete:backup on the server's scope, as a prune job deletes backups:
   * run a job now (canRun), add and edit one (canManage), remove one.
   */
  canRun: boolean;
  canManage: boolean;
  canDelete: boolean;
  /** manage:backup on the server's scope: stop the task a run started. */
  canStop: boolean;
}

// The columns that fold away on a narrow screen.
const WIDE = "hidden lg:table-cell";
const MID = "hidden md:table-cell";

/**
 * A PBS server's prune jobs, read live, with PBS's PruneView columns and
 * actions (www/config/PruneView.js): Add, Edit, Remove, Show Log and Run now,
 * which is a real prune and asks first.
 */
export function PruneJobTable({
  jobs,
  pbsId,
  failed,
  canRun,
  canManage,
  canDelete,
  canStop,
}: PruneJobTableProps) {
  const { t } = useTranslation("backup");
  const runMutation = useRunPruneJob();
  const deleteMutation = useDeletePruneJob();
  const version = usePBSVersion(pbsId);
  // undefined: closed; null: Add; a job id: its Edit.
  const [editing, setEditing] = useState<string | null | undefined>(undefined);
  const [removing, setRemoving] = useState<PBSPruneJob | null>(null);
  const [running, setRunning] = useState<PBSPruneJob | null>(null);
  const [task, setTask] = useState<{ upid: string; title: string } | null>(
    null,
  );
  // A viewer may still open a job's last log; with none of them, no column.
  const anyRowAction =
    canRun || canManage || canDelete || jobs.some((j) => j["last-run-upid"]);

  const addButton =
    canManage && pbsOffers(version, PBS_FEATURES.PRUNE_JOBS) ? (
      <Button
        variant="outline"
        size="sm"
        className="gap-1.5"
        onClick={() => {
          setEditing(null);
        }}
      >
        <Plus className="h-3.5 w-3.5" />
        {t("pruneJobs.add")}
      </Button>
    ) : undefined;

  return (
    <>
      <Panel flush actions={addButton}>
        {failed ? (
          <p className="px-[18px] py-6 text-sm text-destructive">
            {t("pruneJobs.readFailed")}
          </p>
        ) : jobs.length === 0 ? (
          <p className="py-6 text-center text-sm text-muted-foreground">
            {t("pruneJobs.empty")}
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
                <TableHead>{t("verifyJobs.schedule")}</TableHead>
                <TableHead className={MID}>{t("pruneJobs.keep")}</TableHead>
                <TableHead className={MID}>
                  {t("pruneJobs.lastPrune")}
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
                const upid = job["last-run-upid"];
                const endtime = job["last-run-endtime"];
                return (
                  <TableRow key={job.id}>
                    <TableCell className="font-mono font-medium">
                      {job.id}
                    </TableCell>
                    <TableCell>{job.store}</TableCell>
                    <TableCell className={WIDE}>
                      {nsLabel(job.ns ?? "")}
                    </TableCell>
                    <TableCell className={WIDE}>
                      {job["max-depth"] ?? t("verifyJobs.full")}
                    </TableCell>
                    <TableCell className="font-mono text-xs">
                      {job.schedule ?? "-"}
                    </TableCell>
                    <TableCell className={MID}>
                      {keepSummary(job) || "-"}
                    </TableCell>
                    <TableCell className={`${MID} whitespace-nowrap`}>
                      <DateTime
                        value={endtime ? endtime * 1000 : null}
                        fallback="-"
                      />
                    </TableCell>
                    <TableCell className={WIDE}>
                      <LastRunDuration endtime={endtime} upid={upid} />
                    </TableCell>
                    <TableCell>
                      <RunState state={job["last-run-state"] ?? ""} />
                    </TableCell>
                    <TableCell className={`${MID} whitespace-nowrap`}>
                      {/* PBS gives a disabled job no next run. */}
                      {job.disable ? (
                        <span className="text-muted-foreground">
                          {t("common:disabled")}
                        </span>
                      ) : (
                        <NextRun at={job["next-run"]} />
                      )}
                    </TableCell>
                    <TableCell className={WIDE}>{job.comment || "-"}</TableCell>
                    {anyRowAction && (
                      <TableCell>
                        <div className="flex items-center justify-end gap-0.5">
                          {upid && (
                            <Button
                              aria-label={t("pruneJobs.logLabel", {
                                id: job.id,
                              })}
                              title={t("verifyJobs.showLog")}
                              variant="ghost"
                              size="sm"
                              onClick={() => {
                                setTask({
                                  upid,
                                  title: t("pruneJobs.taskTitle", {
                                    id: job.id,
                                  }),
                                });
                              }}
                            >
                              <FileText className="h-4 w-4" />
                            </Button>
                          )}
                          {canRun && (
                            <Button
                              aria-label={t("pruneJobs.runLabel", {
                                id: job.id,
                              })}
                              title={t("verifyJobs.runNow")}
                              variant="ghost"
                              size="sm"
                              disabled={runMutation.isPending}
                              onClick={() => {
                                setRunning(job);
                              }}
                            >
                              <Play className="h-4 w-4" />
                            </Button>
                          )}
                          {canManage && (
                            <Button
                              aria-label={t("pruneJobs.editTitle", {
                                id: job.id,
                              })}
                              title={t("common:edit")}
                              variant="ghost"
                              size="sm"
                              onClick={() => {
                                setEditing(job.id);
                              }}
                            >
                              <Pencil className="h-4 w-4" />
                            </Button>
                          )}
                          {canDelete && (
                            <Button
                              aria-label={t("pruneJobs.removeLabel", {
                                id: job.id,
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
        <PruneJobDialog
          key={editing ?? ""}
          pbsId={pbsId}
          jobId={editing}
          onClose={() => {
            setEditing(undefined);
          }}
        />
      )}
      <ConfirmDeleteDialog
        target={running}
        onClose={() => {
          setRunning(null);
        }}
        onConfirm={(job) => {
          runMutation.mutate(
            { pbsId, jobId: job.id },
            {
              onSuccess: ({ upid }) => {
                setTask({
                  upid,
                  title: t("pruneJobs.taskTitle", { id: job.id }),
                });
              },
            },
          );
        }}
        title={(job) => t("pruneJobs.runTitle", { id: job.id })}
        description={(job) =>
          keepSummary(job)
            ? t("pruneJobs.runDescription", { scope: pruneJobScope(job) })
            : t("pruneJobs.runKeepsAll")
        }
        confirmLabel={t("verifyJobs.runNow")}
      />
      <ConfirmDeleteDialog
        target={removing}
        onClose={() => {
          setRemoving(null);
        }}
        onConfirm={(job) => {
          deleteMutation.mutate({ pbsId, jobId: job.id });
        }}
        title={(job) => t("pruneJobs.removeTitle", { id: job.id })}
        description={() => t("pruneJobs.removeDescription")}
        confirmLabel={t("common:remove")}
      />
      <PBSTaskDialog
        pbsId={pbsId}
        upid={task?.upid ?? null}
        title={task?.title ?? ""}
        canStop={canStop}
        onClose={() => {
          setTask(null);
        }}
      />
    </>
  );
}
