import { useState, useEffect, useCallback } from "react";
import {
  Loader2,
  AlertTriangle,
  XCircle,
  CheckCircle,
  GripVertical,
  ArrowUp,
  ArrowDown,
  X,
  Bell,
} from "lucide-react";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Switch } from "@/components/ui/switch";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from "@/components/ui/dialog";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { useClusterNodes } from "@/features/clusters/api/cluster-queries";
import {
  useCreateRollingUpdateJob,
  useStartRollingUpdateJob,
  usePreflightHA,
  useSSHConfigured,
} from "../api/rolling-update-queries";
import { startJobSteps } from "../lib/start-steps";
import { useNotificationChannels } from "@/features/alerts/api/alert-queries";
import type {
  HAConflict,
  HAPreFlightReport,
  RollingUpdateJob,
} from "@/types/api";
import { describeError } from "@/lib/api-error";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { useTranslation } from "react-i18next";

interface CreateRollingUpdateWizardProps {
  clusterId: string;
  /** Named on every step, so the cluster the job acts on is never a guess. */
  clusterName?: string | undefined;
  /** Called once a "Create and start" job has started, to open its view. */
  onStarted?: (job: RollingUpdateJob) => void;
}

function ConflictCard({ conflict }: { conflict: HAConflict }) {
  const isError = conflict.severity === "error";
  return (
    <div
      className={`flex items-start gap-2 rounded-md border p-3 text-sm ${
        isError
          ? "border-destructive/50 bg-destructive/10"
          : "border-amber-500/50 bg-amber-500/10"
      }`}
    >
      {isError ? (
        <XCircle className="mt-0.5 h-4 w-4 shrink-0 text-destructive" />
      ) : (
        <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0 text-amber-500" />
      )}
      <div>
        <p>{conflict.message}</p>
        <p className="mt-1 text-xs text-muted-foreground">
          Source: {conflict.source}
          {conflict.rule_name ? ` (${conflict.rule_name})` : ""}
        </p>
      </div>
    </div>
  );
}

export function CreateRollingUpdateWizard({
  clusterId,
  clusterName,
  onStarted,
}: CreateRollingUpdateWizardProps) {
  const { t } = useTranslation("security");
  const [open, setOpen] = useState(false);
  const [step, setStep] = useState<"nodes" | "ha_review" | "configure">(
    "nodes",
  );
  const [selectedNodes, setSelectedNodes] = useState<string[]>([]);
  const [parallelism, setParallelism] = useState(1);
  const [rebootAfterUpdate, setRebootAfterUpdate] = useState(false);
  const [autoRestoreGuests, setAutoRestoreGuests] = useState(true);
  const [packageExcludes, setPackageExcludes] = useState("");
  const [haPolicy, setHaPolicy] = useState<"strict" | "warn">("warn");
  const [autoUpgrade, setAutoUpgrade] = useState(true);
  const [preflightReport, setPreflightReport] =
    useState<HAPreFlightReport | null>(null);
  // Errors under "warn" are taken on only by ticking this, so none is passed
  // over unread in a scrolled list.
  const [acceptErrors, setAcceptErrors] = useState(false);
  const [notifyChannelId, setNotifyChannelId] = useState<string>("none");
  const [startImmediately, setStartImmediately] = useState(true);
  const [cephWait, setCephWait] = useState(true);
  const [cephNoout, setCephNoout] = useState(true);
  // As in Proxmox's bulk migrate, ticked by default. Set before the pre-flight,
  // which names the VMs whose migration fails without it.
  const [withLocalDisks, setWithLocalDisks] = useState(true);

  const { data: nodes, isLoading: nodesLoading } = useClusterNodes(clusterId);
  const ssh = useSSHConfigured(clusterId);
  const { data: channels } = useNotificationChannels();
  const createJob = useCreateRollingUpdateJob();
  const startJob = useStartRollingUpdateJob();
  const preflight = usePreflightHA();
  const settle = useSaveOutcome(open);

  const hasSSH = ssh.configured;
  // A failed read is "could not check", not "none" (as in NodeUpdatePanel):
  // the switch stays usable, and the create says if not.
  const sshUnknown = ssh.unknown;
  // On by default, since running the upgrade is what the job is for. Without
  // the cluster's SSH credential the create is refused, so none means manual.
  const effectiveAutoUpgrade = autoUpgrade && (hasSSH || sshUnknown);
  // What the pre-flight checks and the job runs with: at most one per node
  // still selected, which a removal after setting it can leave it above.
  const effectiveParallelism = Math.min(
    parallelism,
    Math.max(1, selectedNodes.length),
  );
  // Whether the cluster runs Ceph, from the pre-flight; null when it did not
  // say. The Ceph options are offered only when it said yes.
  const cephPresent =
    preflightReport?.ceph === undefined
      ? null
      : preflightReport.ceph.status !== "absent";

  const reset = () => {
    setStep("nodes");
    setSelectedNodes([]);
    setParallelism(1);
    setRebootAfterUpdate(false);
    setAutoRestoreGuests(true);
    setPackageExcludes("");
    setHaPolicy("warn");
    setAutoUpgrade(true);
    setPreflightReport(null);
    setAcceptErrors(false);
    setNotifyChannelId("none");
    setStartImmediately(true);
    setCephWait(true);
    setCephNoout(true);
    setWithLocalDisks(true);
  };

  // Run preflight when entering HA review step. Its capacity check depends on
  // how many nodes are drained at once, which is why Parallelism is set on the
  // step before this one.
  useEffect(() => {
    if (step === "ha_review" && selectedNodes.length > 0) {
      settle(
        preflight.mutateAsync({
          clusterId,
          nodes: selectedNodes,
          parallelism: effectiveParallelism,
          with_local_disks: withLocalDisks,
        }),
        {
          action: t("createRollingUpdateWizardActions.checkingHAConstraints"),
          onSuccess: (report) => {
            setPreflightReport(report);
            setAcceptErrors(false);
          },
          onError: () => undefined, // shown below from the mutation's state
        },
      );
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [step]);

  const handleCreate = () => {
    const excludes = packageExcludes
      .split(",")
      .map((s) => s.trim())
      .filter(Boolean);

    createJob.mutate(
      {
        clusterId,
        nodes: selectedNodes,
        parallelism: effectiveParallelism,
        reboot_after_update: rebootAfterUpdate,
        auto_restore_guests: autoRestoreGuests,
        // A manual upgrade is the operator's own apt run; nothing applies these.
        package_excludes: effectiveAutoUpgrade ? excludes : [],
        ha_policy: haPolicy,
        auto_upgrade: effectiveAutoUpgrade,
        ceph_wait: cephWait,
        ceph_noout: cephNoout,
        with_local_disks: withLocalDisks,
        notify_channel_id:
          notifyChannelId !== "none" ? notifyChannelId : undefined,
      },
      {
        onSuccess: (job) => {
          if (startImmediately) {
            startJob.mutate(
              { clusterId, jobId: job.id },
              {
                onSuccess: () => {
                  onStarted?.(job);
                },
              },
            );
          }
          setOpen(false);
          reset();
        },
      },
    );
  };

  const toggleNode = (name: string) => {
    setSelectedNodes((prev) =>
      prev.includes(name) ? prev.filter((n) => n !== name) : [...prev, name],
    );
  };

  const selectAll = () => {
    if (nodes) {
      setSelectedNodes(nodes.map((n) => n.name));
    }
  };

  const moveNode = useCallback((index: number, direction: "up" | "down") => {
    setSelectedNodes((prev) => {
      const next = [...prev];
      const targetIndex = direction === "up" ? index - 1 : index + 1;
      if (targetIndex < 0 || targetIndex >= next.length) return prev;
      const temp = next[targetIndex];
      const current = next[index];
      if (temp === undefined || current === undefined) return prev;
      next[targetIndex] = current;
      next[index] = temp;
      return next;
    });
  }, []);

  const removeNode = useCallback((name: string) => {
    setSelectedNodes((prev) => prev.filter((n) => n !== name));
  }, []);

  const preflightErrors =
    preflightReport?.conflicts.filter((c) => c.severity === "error") ?? [];
  // Not while a re-run is pending: Back from Configure re-runs the pre-flight
  // and the old report, and its tick, would still be on screen.
  const canProceedFromReview =
    !preflight.isPending &&
    preflightReport !== null &&
    (!preflightReport.has_errors || (haPolicy === "warn" && acceptErrors));

  const stepTitle = {
    nodes: "Select nodes",
    ha_review: "HA constraint check",
    configure: "Configure update",
  };

  return (
    <Dialog
      open={open}
      onOpenChange={(v) => {
        setOpen(v);
        if (!v) reset();
      }}
    >
      <DialogTrigger asChild>
        <Button>New rolling update</Button>
      </DialogTrigger>
      <DialogContent className="max-w-lg">
        <DialogHeader>
          <DialogTitle>{stepTitle[step]}</DialogTitle>
          {clusterName !== undefined && (
            <DialogDescription>
              {t("rollingWizardCluster", { name: clusterName })}
            </DialogDescription>
          )}
        </DialogHeader>

        {step === "nodes" && (
          <div className="space-y-4">
            {nodesLoading ? (
              <div className="flex justify-center py-8">
                <Loader2 className="h-6 w-6 animate-spin" />
              </div>
            ) : !nodes || nodes.length === 0 ? (
              <p className="text-sm text-muted-foreground">No nodes found</p>
            ) : (
              <>
                <div className="flex items-center justify-between">
                  <p className="text-sm text-muted-foreground">
                    {selectedNodes.length} of {nodes.length} selected
                  </p>
                  <Button variant="ghost" size="sm" onClick={selectAll}>
                    Select all
                  </Button>
                </div>
                <div className="max-h-48 space-y-2 overflow-auto">
                  {nodes.map((node) => (
                    <label
                      key={node.id}
                      className="flex cursor-pointer items-center gap-3 rounded-md border p-3 hover:bg-accent/50"
                    >
                      <Checkbox
                        checked={selectedNodes.includes(node.name)}
                        onCheckedChange={() => {
                          toggleNode(node.name);
                        }}
                      />
                      <span className="font-medium">{node.name}</span>
                      <span className="ml-auto text-xs text-muted-foreground">
                        {node.status}
                      </span>
                    </label>
                  ))}
                </div>

                {/* Upgrade order — reorderable list */}
                {selectedNodes.length > 1 && (
                  <div>
                    <p className="mb-2 text-sm font-medium">Upgrade order</p>
                    <p className="mb-2 text-xs text-muted-foreground">
                      Nodes will be updated top to bottom. Use arrows to
                      reorder.
                    </p>
                    <div className="max-h-48 space-y-1 overflow-auto">
                      {selectedNodes.map((name, i) => (
                        <div
                          key={name}
                          className="flex items-center gap-2 rounded-md border bg-card px-3 py-2"
                        >
                          <GripVertical className="h-4 w-4 shrink-0 text-muted-foreground" />
                          <span className="mr-1 text-xs font-medium text-muted-foreground">
                            {i + 1}.
                          </span>
                          <span className="flex-1 text-sm font-medium">
                            {name}
                          </span>
                          <div className="flex items-center gap-1">
                            <Button
                              aria-label={`Move ${name} earlier`}
                              variant="ghost"
                              size="icon"
                              className="h-6 w-6"
                              disabled={i === 0}
                              onClick={() => {
                                moveNode(i, "up");
                              }}
                            >
                              <ArrowUp className="h-3 w-3" />
                            </Button>
                            <Button
                              aria-label={`Move ${name} later`}
                              variant="ghost"
                              size="icon"
                              className="h-6 w-6"
                              disabled={i === selectedNodes.length - 1}
                              onClick={() => {
                                moveNode(i, "down");
                              }}
                            >
                              <ArrowDown className="h-3 w-3" />
                            </Button>
                            <Button
                              aria-label={`Remove ${name}`}
                              variant="ghost"
                              size="icon"
                              className="h-6 w-6 text-muted-foreground hover:text-destructive"
                              onClick={() => {
                                removeNode(name);
                              }}
                            >
                              <X className="h-3 w-3" />
                            </Button>
                          </div>
                        </div>
                      ))}
                    </div>
                  </div>
                )}

                <div>
                  <Label htmlFor="parallelism">
                    Parallelism (max nodes updated at once)
                  </Label>
                  <Input
                    id="parallelism"
                    type="number"
                    min={1}
                    max={Math.max(1, selectedNodes.length)}
                    value={effectiveParallelism}
                    onChange={(e) => {
                      setParallelism(
                        Math.max(
                          1,
                          Math.min(
                            selectedNodes.length,
                            Number(e.target.value),
                          ),
                        ),
                      );
                    }}
                  />
                </div>

                <div className="flex items-center justify-between gap-4">
                  <div>
                    <Label htmlFor="with-local-disks">
                      {t("allowLocalDisks")}
                    </Label>
                    <p className="text-xs text-muted-foreground">
                      {t("allowLocalDisksHelp")}
                    </p>
                  </div>
                  <Switch
                    id="with-local-disks"
                    checked={withLocalDisks}
                    onCheckedChange={setWithLocalDisks}
                  />
                </div>
              </>
            )}
            <div className="flex justify-end">
              <Button
                onClick={() => {
                  setPreflightReport(null);
                  setStep("ha_review");
                }}
                disabled={selectedNodes.length === 0}
              >
                Next
              </Button>
            </div>
          </div>
        )}

        {step === "ha_review" && (
          <div className="space-y-4">
            {preflight.isPending ? (
              <div className="flex flex-col items-center gap-2 py-8">
                <Loader2 className="h-6 w-6 animate-spin" />
                <p className="text-sm text-muted-foreground">
                  Checking HA constraints...
                </p>
              </div>
            ) : preflight.isError ? (
              <div className="rounded-md border border-destructive/50 bg-destructive/10 p-4 text-sm">
                <p>
                  Failed to check HA constraints. You can proceed with caution.
                </p>
                <p className="mt-1 text-xs text-muted-foreground">
                  {describeError(preflight.error)}
                </p>
              </div>
            ) : preflightReport !== null &&
              preflightReport.conflicts.length === 0 ? (
              <div className="flex items-center gap-2 rounded-md border border-emerald-500/50 bg-emerald-500/10 p-4 text-sm">
                <CheckCircle className="h-5 w-5 text-emerald-500" />
                <p>No HA conflicts detected. Safe to proceed.</p>
              </div>
            ) : preflightReport !== null ? (
              <div className="space-y-3">
                {preflightReport.has_errors ? (
                  <div
                    role="alert"
                    className="flex items-start gap-2 rounded-md border border-destructive/50 bg-destructive/10 p-3 text-sm"
                  >
                    <XCircle className="mt-0.5 h-4 w-4 shrink-0 text-destructive" />
                    <p>
                      {preflightErrors.length === 1
                        ? "1 problem"
                        : `${String(preflightErrors.length)} problems`}{" "}
                      will make this job fail or overload a node.
                    </p>
                  </div>
                ) : (
                  <p className="text-sm text-muted-foreground">
                    Soft constraints will be temporarily violated:
                  </p>
                )}
                <div className="max-h-64 space-y-2 overflow-auto">
                  {/* Errors first, above the warnings they would sink among. */}
                  {[
                    ...preflightErrors,
                    ...preflightReport.conflicts.filter(
                      (c) => c.severity !== "error",
                    ),
                  ].map((c, i) => (
                    <ConflictCard
                      key={`${String(c.vmid)}-${c.node}-${String(i)}`}
                      conflict={c}
                    />
                  ))}
                </div>
              </div>
            ) : null}

            {/* HA Policy selector */}
            {preflightReport !== null &&
              preflightReport.conflicts.length > 0 && (
                <div className="space-y-2">
                  <Label>Conflict policy</Label>
                  <div className="flex gap-2">
                    <Button
                      variant={haPolicy === "warn" ? "default" : "outline"}
                      size="sm"
                      onClick={() => {
                        setHaPolicy("warn");
                      }}
                    >
                      Warn and proceed
                    </Button>
                    <Button
                      variant={haPolicy === "strict" ? "default" : "outline"}
                      size="sm"
                      onClick={() => {
                        setHaPolicy("strict");
                      }}
                    >
                      Strict (fail on violation)
                    </Button>
                  </div>
                  {haPolicy === "warn" && preflightReport.has_errors && (
                    <div className="flex items-start gap-2">
                      <Checkbox
                        id="accept-preflight-errors"
                        checked={acceptErrors}
                        onCheckedChange={(v) => {
                          setAcceptErrors(v === true);
                        }}
                      />
                      <Label
                        htmlFor="accept-preflight-errors"
                        className="text-sm font-normal leading-snug"
                      >
                        Start anyway, knowing the problems above
                      </Label>
                    </div>
                  )}
                </div>
              )}

            <div className="flex justify-between">
              <Button
                variant="outline"
                onClick={() => {
                  setStep("nodes");
                }}
              >
                Back
              </Button>
              <Button
                onClick={() => {
                  setStep("configure");
                }}
                disabled={!canProceedFromReview && !preflight.isError}
              >
                Next
              </Button>
            </div>
          </div>
        )}

        {step === "configure" && (
          <div className="space-y-4">
            <div className="flex items-center justify-between">
              <div>
                <Label htmlFor="reboot">Reboot after update</Label>
                <p className="text-xs text-muted-foreground">
                  {rebootAfterUpdate
                    ? t("rebootAlwaysHelp")
                    : t("rebootAutoHelp")}
                </p>
              </div>
              <Switch
                id="reboot"
                checked={rebootAfterUpdate}
                onCheckedChange={setRebootAfterUpdate}
              />
            </div>

            <div className="flex items-center justify-between">
              <Label htmlFor="restore">Auto-restore guests</Label>
              <Switch
                id="restore"
                checked={autoRestoreGuests}
                onCheckedChange={setAutoRestoreGuests}
              />
            </div>

            {cephPresent === true && (
              <>
                <div className="flex items-center justify-between gap-4">
                  <div>
                    <Label htmlFor="ceph-wait">{t("cephWaitLabel")}</Label>
                    <p className="text-xs text-muted-foreground">
                      {t("cephWaitHelp")}
                      {effectiveParallelism > 1 && ` ${t("cephOneAtATime")}`}
                    </p>
                  </div>
                  <Switch
                    id="ceph-wait"
                    checked={cephWait}
                    onCheckedChange={setCephWait}
                  />
                </div>
                <div className="flex items-center justify-between gap-4">
                  <div>
                    <Label htmlFor="ceph-noout">{t("cephNooutLabel")}</Label>
                    <p className="text-xs text-muted-foreground">
                      {t("cephNooutHelp")}
                    </p>
                  </div>
                  <Switch
                    id="ceph-noout"
                    checked={cephNoout}
                    onCheckedChange={setCephNoout}
                  />
                </div>
              </>
            )}

            <div className="flex items-center justify-between">
              <div>
                <Label htmlFor="auto-upgrade">Automated upgrade (SSH)</Label>
                <p className="text-xs text-muted-foreground">
                  {hasSSH
                    ? "Run apt dist-upgrade automatically via SSH"
                    : sshUnknown
                      ? "Run apt dist-upgrade via SSH, which needs the cluster's SSH credentials"
                      : "Needs SSH credentials, and this cluster has none yet"}
                </p>
              </div>
              <Switch
                id="auto-upgrade"
                checked={effectiveAutoUpgrade}
                onCheckedChange={setAutoUpgrade}
                disabled={!hasSSH && !sshUnknown}
              />
            </div>

            <div>
              <Label htmlFor="excludes">
                Package excludes (comma-separated)
              </Label>
              <Input
                id="excludes"
                placeholder="e.g. proxmox-kernel-6.17, proxmox-default-kernel"
                value={packageExcludes}
                disabled={!effectiveAutoUpgrade}
                onChange={(e) => {
                  setPackageExcludes(e.target.value);
                }}
              />
              <p className="mt-1 text-xs text-muted-foreground">
                {effectiveAutoUpgrade
                  ? "Exact package names, no wildcards. Each is put on hold for the upgrade and released after it."
                  : "Only the automated upgrade holds packages back."}
              </p>
            </div>

            <div>
              <Label htmlFor="notify-channel">
                <Bell className="mr-1 inline h-3 w-3" />
                Notify on completion/failure
              </Label>
              <Select
                value={notifyChannelId}
                onValueChange={setNotifyChannelId}
              >
                <SelectTrigger id="notify-channel" className="mt-1">
                  <SelectValue placeholder="None (no notification)" />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="none">None</SelectItem>
                  {channels
                    ?.filter((ch) => ch.enabled)
                    .map((ch) => (
                      <SelectItem key={ch.id} value={ch.id}>
                        {ch.name} ({ch.channel_type})
                      </SelectItem>
                    ))}
                </SelectContent>
              </Select>
            </div>

            <div className="flex items-center justify-between">
              <div>
                <Label htmlFor="start-immediately">Start immediately</Label>
                <p className="text-xs text-muted-foreground">
                  Begin the rolling update right after creation
                </p>
              </div>
              <Switch
                id="start-immediately"
                checked={startImmediately}
                onCheckedChange={setStartImmediately}
              />
            </div>

            <p className="text-xs text-muted-foreground">
              Updating {selectedNodes.length} node
              {selectedNodes.length > 1 ? "s" : ""} in order:{" "}
              {selectedNodes.join(" → ")}
            </p>

            {/* What "Create and start" sets going: the Start confirmation's own
                text, since this button starts the job without that dialog. */}
            {startImmediately && (
              <p className="text-sm">
                {startJobSteps(
                  {
                    parallelism: effectiveParallelism,
                    // The wizard always drains (the create's default).
                    drain_guests: true,
                    auto_upgrade: effectiveAutoUpgrade,
                    reboot_after_update: rebootAfterUpdate,
                    auto_restore_guests: autoRestoreGuests,
                    ceph_wait: cephWait,
                    ceph_noout: cephNoout,
                    ceph_present: cephPresent,
                  },
                  t,
                )}
              </p>
            )}

            <div className="flex justify-between">
              <Button
                variant="outline"
                onClick={() => {
                  setStep("ha_review");
                }}
              >
                Back
              </Button>
              <div className="flex gap-2">
                <Button
                  variant="outline"
                  onClick={() => {
                    setOpen(false);
                    reset();
                  }}
                  disabled={createJob.isPending}
                >
                  Cancel
                </Button>
                <Button onClick={handleCreate} disabled={createJob.isPending}>
                  {createJob.isPending && (
                    <Loader2 className="mr-2 h-4 w-4 animate-spin" />
                  )}
                  {startImmediately ? "Create and start" : "Create job"}
                </Button>
              </div>
            </div>
          </div>
        )}
      </DialogContent>
    </Dialog>
  );
}
