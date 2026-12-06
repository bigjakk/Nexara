import { useState } from "react";
import { Check, Pencil, Play, Plus, Trash2 } from "lucide-react";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";
import { Button } from "@/components/ui/button";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { ConfirmDeleteDialog } from "@/components/ConfirmDeleteDialog";
import { QueryStateNotice } from "@/components/QueryStateNotice";
import { Panel } from "@/components/page/Panel";
import { NextRun } from "@/features/backup/components/VerifyJobTable";
import { useAuth } from "@/hooks/useAuth";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { describeError } from "@/lib/api-error";
import { cn } from "@/lib/utils";
import { useTaskLogStore } from "@/stores/task-log-store";
import {
  useDeleteRealmSyncJob,
  useRealmSyncJobs,
  type RealmSyncJob,
} from "../../api/realm-sync-job-queries";
import { jobRunBody } from "../../lib/realm-sync-job-forms";
import { SelfCredentialConfirm } from "../SelfCredentialConfirm";
import { isOverridable } from "../selfCredentialRefusal";
import { RealmSyncJobDialog } from "./RealmSyncJobDialog";
import { useSyncAccessRealm } from "./useSyncAccessRealm";

/**
 * Proxmox's Realm Sync Jobs (dc/RealmSyncJob.js), under the Realms: Enabled, Name,
 * Realm, Schedule, Next Run and Comment, with Add, Edit, Remove and Run Now. A
 * disabled job is dimmed.
 */
export function RealmSyncJobsPanel({ clusterId }: { clusterId: string }) {
  const { t } = useTranslation("access");
  const { canManage } = useAuth();
  const jobs = useRealmSyncJobs(clusterId);
  const del = useDeleteRealmSyncJob(clusterId);
  const settle = useSaveOutcome();
  const [editing, setEditing] = useState<RealmSyncJob | "new" | null>(null);
  const [removing, setRemoving] = useState<RealmSyncJob | null>(null);
  const writable = canManage("access");
  const rows = jobs.data ?? [];

  return (
    <Panel
      flush
      title={t("realms.jobs.title")}
      actions={
        writable ? (
          <Button
            size="sm"
            onClick={() => {
              setEditing("new");
            }}
          >
            <Plus className="mr-1.5 h-4 w-4" />
            {t("realms.form.addMenu")}
          </Button>
        ) : undefined
      }
    >
      {rows.length === 0 ? (
        <div className="px-4 pb-4">
          <QueryStateNotice
            query={jobs}
            subject={t("realms.jobs.title").toLowerCase()}
            empty={t("realms.jobs.none")}
          />
        </div>
      ) : (
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>{t("realms.jobs.enabled")}</TableHead>
              <TableHead>{t("realms.jobs.name")}</TableHead>
              <TableHead>{t("realms.realm")}</TableHead>
              <TableHead>{t("realms.jobs.schedule")}</TableHead>
              <TableHead>{t("realms.jobs.nextRun")}</TableHead>
              <TableHead>{t("realms.comment")}</TableHead>
              <TableHead className="w-0" />
            </TableRow>
          </TableHeader>
          <TableBody>
            {rows.map((job) => (
              <TableRow
                key={job.id}
                className={cn(!job.enabled && "opacity-60")}
              >
                <TableCell>
                  {job.enabled && (
                    <Check
                      className="h-4 w-4"
                      aria-label={t("realms.jobs.enabled")}
                    />
                  )}
                </TableCell>
                <TableCell className="font-mono text-[12.5px]">
                  {job.id}
                </TableCell>
                <TableCell>{job.realm}</TableCell>
                <TableCell className="font-mono text-[12.5px]">
                  {job.schedule}
                </TableCell>
                <TableCell>
                  <NextRun at={job.enabled ? job["next-run"] : undefined} />
                </TableCell>
                <TableCell className="max-w-[20rem] truncate">
                  {job.comment}
                </TableCell>
                <TableCell>
                  {writable && (
                    <div className="flex justify-end gap-1">
                      <RunNowControl clusterId={clusterId} job={job} />
                      <Button
                        variant="ghost"
                        size="icon"
                        aria-label={t("realms.jobs.edit", { id: job.id })}
                        onClick={() => {
                          setEditing(job);
                        }}
                      >
                        <Pencil className="h-4 w-4" />
                      </Button>
                      <Button
                        variant="ghost"
                        size="icon"
                        aria-label={t("realms.jobs.remove", { id: job.id })}
                        onClick={() => {
                          setRemoving(job);
                        }}
                      >
                        <Trash2 className="h-4 w-4" />
                      </Button>
                    </div>
                  )}
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      )}
      {editing !== null && (
        <RealmSyncJobDialog
          clusterId={clusterId}
          job={editing === "new" ? null : editing}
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
        title={(job) => t("realms.jobs.removeTitle", { id: job.id })}
        description={() => t("realms.jobs.removeBody")}
        confirmLabel={t("realms.form.removeAction")}
        onConfirm={(job) => {
          settle(del.mutateAsync(job.id), {
            action: t("realms.jobs.removing", { id: job.id }),
            onError: (err) => {
              toast.error(describeError(err) || t("realms.jobs.removeFailed"));
            },
          });
        }}
      />
    </Panel>
  );
}

/**
 * Run Now (RealmSyncJob.js runNow): the job's own scope, enable-new and
 * remove-vanished, to the realm's sync. One that removes asks first, and the
 * guard's 409 asks for the override that sends force.
 */
function RunNowControl({
  clusterId,
  job,
}: {
  clusterId: string;
  job: RealmSyncJob;
}) {
  const { t } = useTranslation("access");
  const sync = useSyncAccessRealm(clusterId, job.realm);
  const settle = useSaveOutcome();
  const setFocusedTask = useTaskLogStore((s) => s.setFocusedTask);
  const body = jobRunBody(job);
  const removes = body.remove_vanished !== "none";
  const [confirming, setConfirming] = useState(false);
  const [override, setOverride] = useState<string | null>(null);

  const run = (force: boolean) => {
    settle(sync.mutateAsync({ body, force }), {
      action: t("realms.sync.syncing", { realm: job.realm }),
      onSuccess: (res) => {
        setOverride(null);
        setFocusedTask({
          clusterId,
          upid: res.upid,
          description: t("realms.sync.syncTask", { realm: job.realm }),
        });
      },
      onError: (err) => {
        if (!force && isOverridable(err)) {
          setOverride(err.message);
          return;
        }
        setOverride(null);
        toast.error(describeError(err) || t("realms.sync.failed"));
      },
    });
  };

  return (
    <>
      <Button
        variant="ghost"
        size="icon"
        aria-label={t("realms.jobs.runNow", { id: job.id })}
        title={t("realms.jobs.runNowTitle")}
        disabled={sync.isPending}
        onClick={() => {
          if (removes) setConfirming(true);
          else run(false);
        }}
      >
        <Play className="h-4 w-4" />
      </Button>
      <ConfirmDeleteDialog
        target={confirming ? job : null}
        onClose={() => {
          setConfirming(false);
        }}
        title={() => t("realms.sync.removeTitle", { realm: job.realm })}
        description={() =>
          t("realms.sync.removeBody", { what: body.remove_vanished })
        }
        confirmLabel={t("realms.sync.sync")}
        onConfirm={() => {
          run(false);
        }}
      />
      {override !== null && (
        <SelfCredentialConfirm
          title={t("realms.sync.overrideTitle")}
          message={override}
          confirmValue={job.realm}
          actionLabel={t("realms.sync.overrideAction")}
          pending={sync.isPending}
          onCancel={() => {
            setOverride(null);
          }}
          onConfirm={() => {
            run(true);
          }}
        />
      )}
    </>
  );
}
