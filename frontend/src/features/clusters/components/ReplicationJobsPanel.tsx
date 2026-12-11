import { useEffect, useMemo, useRef, useState } from "react";
import { Panel } from "@/components/page/Panel";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Skeleton } from "@/components/ui/skeleton";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { FileText, Loader2, Pencil, Play, Plus, Trash2 } from "lucide-react";
import { useAuth } from "@/hooks/useAuth";
import { ConfirmDeleteDialog } from "@/components/ConfirmDeleteDialog";
import {
  useReplicationJob,
  useReplicationJobs,
  useCreateReplicationJob,
  useUpdateReplicationJob,
  useDeleteReplicationJob,
  useTriggerReplication,
} from "@/features/replication/api/replication-queries";
import type {
  ReplicationDeletable,
  ReplicationJob,
  ReplicationJobChange,
} from "@/features/replication/api/replication-queries";
import {
  DEFAULT_SCHEDULE,
  nextJobId,
} from "@/features/replication/lib/replication-form";
import { ScheduleBuilder } from "@/features/backup/components/ScheduleBuilder";
import { ScheduleSimulatorDialog } from "@/features/backup/components/ScheduleSimulatorDialog";
import { NextRun } from "@/features/backup/components/VerifyJobTable";
import { formatRunDuration } from "@/features/backup/lib/verify-job";
import { ClusterHistoryButton } from "@/features/history/components/ClusterHistoryButton";
import { clusterHistories } from "@/features/history/lib/cluster-histories";
import {
  useClusterVMs,
  useClusterNodes,
} from "@/features/clusters/api/cluster-queries";
import { DateTime } from "@/components/DateTime";
import { ReplicationLogDialog } from "./ReplicationLogDialog";
import { usePinnedRead } from "@/hooks/usePinnedRead";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { ApiClientError } from "@/lib/api-client";
import { describeError } from "@/lib/api-error";
import { useTranslation } from "react-i18next";

/** The columns that fold away on a narrow screen. */
const FOLD = "hidden md:table-cell";

/** A job whose last runs failed, as its node reports it. */
function isFailing(job: ReplicationJob): boolean {
  return (job.fail_count ?? 0) > 0 || Boolean(job.error);
}

interface ReplicationJobsPanelProps {
  clusterId: string;
  /** A guest's panel: its jobs only, and Add fixes it (Proxmox's guest tab). */
  guest?: number;
  /** A node's panel: the jobs it sources (Proxmox's node tab). */
  sourceNode?: string;
}

export function ReplicationJobsPanel({
  clusterId,
  guest,
  sourceNode,
}: ReplicationJobsPanelProps) {
  const { t } = useTranslation("clusters");
  const { canManage } = useAuth();
  const jobsQuery = useReplicationJobs(clusterId);
  // Proxmox masks replication on a standalone node: a job needs a target.
  // Read only by a role that can create: a guest page's viewer may lack view:node.
  const nodeCount = useClusterNodes(canManage("replication") ? clusterId : "")
    .data?.length;
  const standalone = nodeCount !== undefined && nodeCount < 2;
  const deleteJob = useDeleteReplicationJob(clusterId);
  const triggerJob = useTriggerReplication(clusterId);

  const [createOpen, setCreateOpen] = useState(false);
  const [editJob, setEditJob] = useState<ReplicationJob | null>(null);
  const [logJob, setLogJob] = useState<ReplicationJob | null>(null);
  const [pendingDelete, setPendingDelete] = useState<ReplicationJob | null>(
    null,
  );

  const formatTime = (ts?: number) => (
    <DateTime value={ts === undefined ? null : ts * 1000} />
  );

  const jobs = (jobsQuery.data ?? []).filter(
    (job) =>
      (guest === undefined || job.guest === guest) &&
      (sourceNode === undefined || job.source === sourceNode),
  );
  const failing = jobs.filter((job) => !job.disable && isFailing(job)).length;

  return (
    <>
      <Panel
        flush
        title="Replication jobs"
        aside={
          jobs.length === 0
            ? undefined
            : failing > 0
              ? `${String(jobs.length)}, ${String(failing)} failing`
              : String(jobs.length)
        }
        actions={
          <>
            {/* The history is the cluster's: a guest's or node's panel has none of its own. */}
            {guest === undefined && sourceNode === undefined && (
              <ClusterHistoryButton
                history={clusterHistories.replication(clusterId)}
                title="replication jobs"
              />
            )}
            {canManage("replication") && (
              <Dialog open={createOpen} onOpenChange={setCreateOpen}>
                {/* A disabled button takes no hover: the title sits on a wrapper. */}
                <span
                  title={
                    standalone ? t("clusterReplicationTab.needTwo") : undefined
                  }
                >
                  <DialogTrigger asChild>
                    <Button size="sm" disabled={standalone}>
                      <Plus className="mr-2 h-4 w-4" />
                      Create job
                    </Button>
                  </DialogTrigger>
                </span>
                <DialogContent className="max-w-md">
                  <DialogHeader>
                    <DialogTitle>Create replication job</DialogTitle>
                  </DialogHeader>
                  <CreateJobForm
                    clusterId={clusterId}
                    fixedGuest={guest}
                    onSuccess={() => {
                      setCreateOpen(false);
                    }}
                  />
                </DialogContent>
              </Dialog>
            )}
          </>
        }
      >
        {jobsQuery.isLoading ? (
          <div className="px-[18px]">
            <Skeleton className="h-20 w-full" />
          </div>
        ) : jobs.length === 0 ? (
          <p className="px-[18px] text-sm text-muted-foreground">
            No replication jobs configured.
          </p>
        ) : (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>ID</TableHead>
                {guest === undefined && <TableHead>Guest</TableHead>}
                <TableHead>Target</TableHead>
                <TableHead>Schedule</TableHead>
                <TableHead>Comment</TableHead>
                <TableHead>Last sync</TableHead>
                <TableHead className={FOLD}>
                  {t("clusterReplicationTab.duration")}
                </TableHead>
                <TableHead className={FOLD}>
                  {t("clusterReplicationTab.nextSync")}
                </TableHead>
                <TableHead>Status</TableHead>
                <TableHead className="text-right">
                  <span className="sr-only">Actions</span>
                </TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {jobs.map((job) => (
                <TableRow key={job.id}>
                  <TableCell className="font-medium">
                    {job.id}
                    <ClusterHistoryButton
                      history={clusterHistories.replicationJob(
                        clusterId,
                        job.id,
                      )}
                      title={job.id}
                    />
                  </TableCell>
                  {guest === undefined && <TableCell>{job.guest}</TableCell>}
                  <TableCell>{job.target}</TableCell>
                  <TableCell className="text-xs">
                    {job.schedule ?? "*/15"}
                  </TableCell>
                  <TableCell
                    className="max-w-[150px] truncate text-xs text-muted-foreground"
                    title={job.comment ?? ""}
                  >
                    {job.comment ?? "—"}
                  </TableCell>
                  <TableCell className="text-xs">
                    {job.pid
                      ? t("clusterReplicationTab.syncing")
                      : formatTime(job.last_sync)}
                  </TableCell>
                  <TableCell className={`${FOLD} text-xs`}>
                    {job.duration === undefined
                      ? "-"
                      : formatRunDuration(job.duration)}
                  </TableCell>
                  <TableCell className={`${FOLD} text-xs`}>
                    <NextRun at={job.next_sync} />
                  </TableCell>
                  <TableCell>
                    {job.remove_job && (job.disable || !job.status_known) ? (
                      // Proxmox shows a job marked for removal whatever else holds.
                      <Badge variant="secondary" title={job.error}>
                        Removal scheduled
                      </Badge>
                    ) : job.disable ? (
                      <Badge variant="secondary" title={job.error}>
                        Disabled
                      </Badge>
                    ) : !job.status_known ? (
                      <Badge
                        variant="secondary"
                        title="No node reported this job's status"
                      >
                        Unknown
                      </Badge>
                    ) : job.pid ? (
                      // Proxmox's node view shows a sync in progress as a spinner alone.
                      <Loader2
                        role="img"
                        aria-label={t("clusterReplicationTab.syncing")}
                        className="h-4 w-4 animate-spin text-muted-foreground"
                      />
                    ) : isFailing(job) ? (
                      <Badge variant="destructive" title={job.error}>
                        {job.remove_job ? "Removal scheduled, error" : "Error"}{" "}
                        ({job.fail_count ?? 0})
                      </Badge>
                    ) : job.remove_job ? (
                      <Badge variant="secondary">Removal scheduled</Badge>
                    ) : (
                      <Badge variant="healthy">OK</Badge>
                    )}
                  </TableCell>
                  <TableCell className="whitespace-nowrap text-right">
                    {/* The log is on the node that reported the job. */}
                    {job.status_known && job.source && (
                      <Button
                        variant="ghost"
                        size="sm"
                        className="text-muted-foreground hover:text-foreground"
                        aria-label={t("clusterReplicationTab.logLabel", {
                          id: job.id,
                        })}
                        title={t("common:log")}
                        onClick={() => {
                          setLogJob(job);
                        }}
                      >
                        <FileText className="h-4 w-4" />
                      </Button>
                    )}
                    {canManage("replication") && (
                      <>
                        <Button
                          variant="ghost"
                          size="sm"
                          className="text-muted-foreground hover:text-foreground"
                          aria-label={`Edit replication job ${job.id}`}
                          title="Edit job"
                          onClick={() => {
                            setEditJob(job);
                          }}
                        >
                          <Pencil className="h-4 w-4" />
                        </Button>
                        {job.source && (
                          <Button
                            variant="ghost"
                            size="sm"
                            className="text-muted-foreground hover:text-foreground"
                            onClick={() => {
                              triggerJob.mutate({
                                id: job.id,
                                node: job.source ?? "",
                              });
                            }}
                            aria-label={`Trigger sync for replication job ${job.id}`}
                            title="Trigger sync now"
                          >
                            <Play className="h-4 w-4" />
                          </Button>
                        )}
                        <Button
                          aria-label={`Delete replication job ${job.id}`}
                          variant="ghost"
                          size="sm"
                          className="text-muted-foreground hover:text-destructive"
                          onClick={() => {
                            setPendingDelete(job);
                          }}
                        >
                          <Trash2 className="h-4 w-4" />
                        </Button>
                      </>
                    )}
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        )}
      </Panel>

      {/*
        What the delete does, from pve-manager PVE/API2/ReplicationConfig.pm
        "delete": this Remove sends neither keep nor force, as Proxmox's
        does, so a local job gets remove_job=full. PVE/ReplicationState.pm
        job_status gives a job marked for removal next_sync 1, the earliest,
        even when disabled, so
        the replication runner's next pass takes it up: pve-guest-common
        PVE/Replication.pm replicate() removes the job's replicated volumes
        on the target over SSH (remote_prepare_local_job with an empty volume
        list) and its replication snapshots on the source, and only then drops
        the job from the config.
      */}
      <ConfirmDeleteDialog
        target={pendingDelete}
        onClose={() => {
          setPendingDelete(null);
        }}
        onConfirm={(job) => {
          deleteJob.mutate(job.id);
        }}
        title={(job) => `Delete replication job ${job.id}?`}
        description={(job) =>
          `Proxmox deletes the copy of guest ${String(job.guest)}'s disks on ${job.target}, which cannot be recovered, and the job's replication snapshots. The guest and its own disks are not touched.`
        }
      />

      {editJob != null && (
        // Keyed on the job: its pinned read is that job's.
        <EditJobDialog
          key={editJob.id}
          clusterId={clusterId}
          job={editJob}
          onClose={() => {
            setEditJob(null);
          }}
        />
      )}

      {logJob?.source && (
        <ReplicationLogDialog
          clusterId={clusterId}
          jobId={logJob.id}
          node={logJob.source}
          onClose={() => {
            setLogJob(null);
            // As Proxmox's log window does: the run it showed may have ended.
            void jobsQuery.refetch();
          }}
        />
      )}
    </>
  );
}

// --- Create Job Form ---

function CreateJobForm({
  clusterId,
  fixedGuest,
  onSuccess,
}: {
  clusterId: string;
  fixedGuest?: number | undefined;
  onSuccess: () => void;
}) {
  const { t } = useTranslation("clusters");
  const vmsQuery = useClusterVMs(clusterId);
  const nodesQuery = useClusterNodes(clusterId);
  const jobsQuery = useReplicationJobs(clusterId);
  const createJob = useCreateReplicationJob(clusterId);
  const settle = useSaveOutcome();
  // Proxmox's Add window reads the list as it opens: never number from a stale one.
  const refetchJobs = jobsQuery.refetch;
  useEffect(() => {
    void refetchJobs();
  }, [refetchJobs]);

  const [pickedGuest, setSelectedGuest] = useState("");
  const selectedGuest =
    fixedGuest === undefined ? pickedGuest : String(fixedGuest);
  const [target, setTarget] = useState("");
  const [schedule, setSchedule] = useState(DEFAULT_SCHEDULE);
  const [rate, setRate] = useState("");
  const [comment, setComment] = useState("");
  const [enabled, setEnabled] = useState(true);

  // As Proxmox's Add window: the guest's highest job number plus one.
  const jobId = useMemo(
    () => (selectedGuest ? nextJobId(selectedGuest, jobsQuery.data ?? []) : ""),
    [jobsQuery.data, selectedGuest],
  );
  // A guest's own node is no target; an offline node cannot take one.
  const guestNodeId = (vmsQuery.data ?? []).find(
    (vm) => String(vm.vmid) === selectedGuest,
  )?.node_id;
  const targets = (nodesQuery.data ?? []).filter(
    (n) => n.status === "online" && n.id !== guestNodeId,
  );

  const handleCreate = (e: React.SyntheticEvent) => {
    e.preventDefault();
    // A submit from the schedule simulator's portal bubbles through React.
    if (e.target !== e.currentTarget) return;
    if (!selectedGuest || !target) return;
    const sched = schedule.trim();
    settle(
      createJob.mutateAsync({
        id: jobId,
        type: "local",
        target,
        // Proxmox omits the default schedule and an empty field.
        ...(sched !== "" && sched !== DEFAULT_SCHEDULE
          ? { schedule: sched }
          : {}),
        ...(rate ? { rate } : {}),
        ...(comment ? { comment } : {}),
        ...(enabled ? {} : { disable: 1 }),
      }),
      {
        action: t("clusterReplicationTabActions.creatingReplicationJobJobId", {
          jobId,
        }),
        onSuccess,
        onError: () => undefined, // shown below from the mutation's state
      },
    );
  };

  return (
    <form onSubmit={handleCreate} className="space-y-4">
      <div className="space-y-2">
        <Label>VM / CT</Label>
        {fixedGuest !== undefined ? (
          <p className="text-sm">{fixedGuest}</p>
        ) : (
          <Select value={selectedGuest} onValueChange={setSelectedGuest}>
            <SelectTrigger>
              <SelectValue placeholder="Select a VM or CT..." />
            </SelectTrigger>
            <SelectContent>
              {(vmsQuery.data ?? []).map((vm) => (
                <SelectItem key={vm.vmid} value={String(vm.vmid)}>
                  {vm.vmid}: {vm.name} ({vm.type})
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        )}
      </div>

      <div className="space-y-2">
        <Label>Target node</Label>
        <Select value={target} onValueChange={setTarget}>
          <SelectTrigger>
            <SelectValue placeholder="Select target node..." />
          </SelectTrigger>
          <SelectContent>
            {targets.map((node) => (
              <SelectItem key={node.name} value={node.name}>
                {node.name}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      </div>

      <div className="space-y-2">
        <Label>Schedule</Label>
        <ScheduleBuilder value={schedule} onChange={setSchedule} />
        <ScheduleSimulatorDialog
          clusterId={clusterId}
          schedule={schedule}
          variant="button"
        />
      </div>

      <div className="space-y-2">
        <Label>Rate limit (MB/s, optional)</Label>
        <Input
          value={rate}
          onChange={(e) => {
            setRate(e.target.value);
          }}
          placeholder="e.g. 10"
        />
      </div>

      <div className="space-y-2">
        <Label>Comment</Label>
        <Input
          value={comment}
          onChange={(e) => {
            setComment(e.target.value);
          }}
          placeholder="Optional description"
        />
      </div>

      <div className="space-y-2">
        <Label>Enabled</Label>
        <Select
          value={enabled ? "0" : "1"}
          onValueChange={(v) => {
            setEnabled(v === "0");
          }}
        >
          <SelectTrigger>
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="0">{t("common:enabled")}</SelectItem>
            <SelectItem value="1">{t("common:disabled")}</SelectItem>
          </SelectContent>
        </Select>
      </div>

      {jobId && (
        <p className="text-xs text-muted-foreground">Job ID: {jobId}</p>
      )}

      {createJob.isError && (
        <p className="text-sm text-destructive">{createJob.error.message}</p>
      )}

      {createJob.isSuccess && (
        <p className="text-sm text-muted-foreground">
          Replication job created successfully.
        </p>
      )}

      <Button
        type="submit"
        disabled={
          !selectedGuest ||
          !targets.some((n) => n.name === target) ||
          schedule.trim() === "" ||
          createJob.isPending
        }
      >
        {createJob.isPending ? "Creating..." : "Create"}
      </Button>
    </form>
  );
}

// --- Edit Job Dialog ---

interface JobDraft {
  schedule: string;
  rate: string;
  comment: string;
  enabled: boolean;
}

function jobDraft(job: ReplicationJob): JobDraft {
  return {
    schedule: job.schedule ?? "",
    rate: job.rate ?? "",
    comment: job.comment ?? "",
    enabled: !job.disable,
  };
}

/** The same rate, typed as 10 or as 10.0. */
function sameRate(a: string, b: string): boolean {
  return a === b || (a !== "" && b !== "" && Number(a) === Number(b));
}

/**
 * What an edit sends: the settings that moved, with Proxmox's delete for one
 * put back to its default, as its own editor does (grid/Replication.js
 * onGetValues, delete_if_default): a rate or comment emptied, a schedule
 * emptied or set to every 15 minutes, and Enabled.
 */
function jobChange(
  opened: ReplicationJob,
  draft: JobDraft,
): ReplicationJobChange {
  const change: ReplicationJobChange = {};
  const cleared: ReplicationDeletable[] = [];
  const schedule = (v: string) =>
    v.trim() === DEFAULT_SCHEDULE ? "" : v.trim();
  if (schedule(draft.schedule) !== schedule(opened.schedule ?? "")) {
    if (schedule(draft.schedule) === "") cleared.push("schedule");
    else change.schedule = draft.schedule.trim();
  }
  const rate = draft.rate.trim();
  if (!sameRate(rate, opened.rate ?? "")) {
    if (rate === "") cleared.push("rate");
    else change.rate = rate;
  }
  if (draft.comment !== (opened.comment ?? "")) {
    if (draft.comment === "") cleared.push("comment");
    else change.comment = draft.comment;
  }
  if (draft.enabled !== !opened.disable) {
    if (draft.enabled) cleared.push("disable");
    else change.disable = 1;
  }
  if (cleared.length > 0) change.delete = cleared;
  return change;
}

/**
 * Proxmox's Edit Replication Job. It reads the job afresh and saves what moved
 * with that read's digest, so Proxmox refuses the save, and the dialog offers
 * Reload, if a job changed since.
 */
function EditJobDialog({
  clusterId,
  job,
  onClose,
}: {
  clusterId: string;
  job: ReplicationJob;
  onClose: () => void;
}) {
  const { t } = useTranslation("clusters");
  const query = useReplicationJob(clusterId, job.id);
  const { opened, generation, reload } = usePinnedRead(query);
  const updateJob = useUpdateReplicationJob(clusterId);
  const settle = useSaveOutcome(job.id);
  const [stale, setStale] = useState(false);
  const [reloading, setReloading] = useState(false);
  const [error, setError] = useState("");
  // Set as Save is pressed: a second press would send the same digest.
  const sending = useRef(false);

  const onReload = () => {
    setError("");
    setReloading(true);
    void reload().then((ok) => {
      setReloading(false);
      if (ok) setStale(false);
      else setError(t("clusterReplicationTab.readFailed"));
    });
  };

  const onSave = (change: ReplicationJobChange) => {
    if (sending.current || opened === null) return;
    sending.current = true;
    setError("");
    const sent = updateJob.mutateAsync({
      id: job.id,
      ...change,
      ...(opened.digest ? { digest: opened.digest } : {}),
    });
    const release = () => {
      sending.current = false;
    };
    sent.then(release, release);
    settle(sent, {
      action: t("clusterReplicationTabActions.savingReplicationJobId", {
        id: job.id,
      }),
      onSuccess: onClose,
      onError: (err) => {
        setStale(err instanceof ApiClientError && err.status === 409);
        setError(describeError(err) || t("clusterReplicationTab.saveFailed"));
      },
    });
  };

  return (
    <Dialog
      open
      onOpenChange={(v) => {
        if (!v) onClose();
      }}
    >
      <DialogContent className="max-w-md">
        <DialogHeader>
          <DialogTitle>Edit replication job: {job.id}</DialogTitle>
        </DialogHeader>
        {opened === null ? (
          query.isError && !query.isFetching ? (
            <div className="space-y-4">
              <p className="text-sm text-destructive">
                {t("clusterReplicationTab.readFailed")}
              </p>
              <div className="flex gap-2">
                <Button
                  onClick={() => {
                    void query.refetch();
                  }}
                >
                  {t("common:refresh")}
                </Button>
                <Button variant="outline" onClick={onClose}>
                  {t("common:cancel")}
                </Button>
              </div>
            </div>
          ) : (
            <Skeleton className="h-48 w-full" />
          )
        ) : (
          <EditJobForm
            key={generation}
            opened={opened}
            pending={updateJob.isPending || reloading}
            stale={stale}
            error={error}
            onReload={onReload}
            onSave={onSave}
            onCancel={onClose}
          />
        )}
      </DialogContent>
    </Dialog>
  );
}

function EditJobForm({
  opened,
  pending,
  stale,
  error,
  onReload,
  onSave,
  onCancel,
}: {
  /** The job as the dialog read it. */
  opened: ReplicationJob;
  pending: boolean;
  /** The save was refused for a stale digest: Save stays shut until Reload. */
  stale: boolean;
  error: string;
  onReload: () => void;
  onSave: (change: ReplicationJobChange) => void;
  onCancel: () => void;
}) {
  const { t } = useTranslation("clusters");
  const [draft, setDraft] = useState(() => jobDraft(opened));
  const patch = (next: Partial<JobDraft>) => {
    setDraft((d) => ({ ...d, ...next }));
  };
  const change = jobChange(opened, draft);
  const unchanged = Object.keys(change).length === 0;

  return (
    <form
      onSubmit={(e) => {
        e.preventDefault();
        onSave(change);
      }}
      className="space-y-4"
    >
      <div className="grid grid-cols-2 gap-4 text-sm">
        <div>
          <span className="text-muted-foreground">Guest:</span>{" "}
          <span className="font-medium">{opened.guest}</span>
        </div>
        <div>
          <span className="text-muted-foreground">Target:</span>{" "}
          <span className="font-medium">{opened.target}</span>
        </div>
      </div>

      <div className="space-y-2">
        <Label htmlFor="rep-schedule">Schedule (cron)</Label>
        <Input
          id="rep-schedule"
          value={draft.schedule}
          onChange={(e) => {
            patch({ schedule: e.target.value });
          }}
          placeholder={DEFAULT_SCHEDULE}
        />
      </div>

      <div className="space-y-2">
        <Label htmlFor="rep-rate">Rate limit (MB/s, optional)</Label>
        <Input
          id="rep-rate"
          value={draft.rate}
          onChange={(e) => {
            patch({ rate: e.target.value });
          }}
          placeholder="e.g. 10"
        />
      </div>

      <div className="space-y-2">
        <Label htmlFor="rep-comment">Comment</Label>
        <Input
          id="rep-comment"
          value={draft.comment}
          onChange={(e) => {
            patch({ comment: e.target.value });
          }}
          placeholder="Optional description"
        />
      </div>

      <div className="space-y-2">
        <Label>Enabled</Label>
        <Select
          value={draft.enabled ? "0" : "1"}
          onValueChange={(v) => {
            patch({ enabled: v === "0" });
          }}
        >
          <SelectTrigger>
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="0">Enabled</SelectItem>
            <SelectItem value="1">Disabled</SelectItem>
          </SelectContent>
        </Select>
      </div>

      {error && (
        <p className="text-sm text-destructive">
          {error}
          {stale && (
            <>
              {" "}
              <Button
                type="button"
                variant="link"
                size="sm"
                className="h-auto p-0"
                disabled={pending}
                onClick={onReload}
              >
                {t("clusterReplicationTab.reload")}
              </Button>
            </>
          )}
        </p>
      )}

      <div className="flex gap-2">
        <Button type="submit" disabled={unchanged || pending || stale}>
          {pending ? "Saving..." : "Save"}
        </Button>
        <Button type="button" variant="outline" onClick={onCancel}>
          Cancel
        </Button>
      </div>
    </form>
  );
}
