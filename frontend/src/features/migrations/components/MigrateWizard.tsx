import { checkLabel } from "@/features/migrations/lib/job-summary";
import { useState, useEffect } from "react";
import { useTranslation } from "react-i18next";
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from "@/components/ui/dialog";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Switch } from "@/components/ui/switch";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { UsageBar } from "@/components/UsageBar";
import { MigrationStatusText } from "./MigrationStatusText";
import { sessionScope } from "@/lib/api-client";
import { DiskMoveOptions } from "@/features/storage/components/DiskMoveOptions";
import { contentAllows } from "@/features/storage/lib/content-types";
import { parseBwlimit } from "@/features/storage/lib/disk-move";
import { isNodePVEAtLeast, PVE_NODE_FEATURES } from "@/lib/pve-version";
import { useClusters } from "@/features/dashboard/api/dashboard-queries";
import {
  useClusterNodes,
  useClusterStorage,
  useClusterContainers,
  useNodeBridges,
} from "@/features/clusters/api/cluster-queries";
import { useClusterMetrics } from "@/hooks/useMetrics";
import {
  useCreateMigration,
  useRunPreFlightCheck,
  useExecuteMigration,
  useMigrationJob,
} from "../api/migration-queries";
import type {
  CreateMigrationRequest,
  MigrationType,
  VMType,
  CheckSeverity,
} from "../types/migration";
import {
  ArrowLeftRight,
  CheckCircle2,
  XCircle,
  AlertTriangle,
  Loader2,
  Plus,
} from "lucide-react";
import { containerState } from "@/lib/guest-state";

type WizardStep = "config" | "preflight" | "progress";

const severityIcon: Record<CheckSeverity, React.ReactNode> = {
  pass: <CheckCircle2 className="h-4 w-4 text-emerald-500" />,
  warn: <AlertTriangle className="h-4 w-4 text-amber-500" />,
  fail: <XCircle className="h-4 w-4 text-red-500" />,
};

export function MigrateWizard() {
  const { t } = useTranslation("vms");
  const [open, setOpen] = useState(false);
  const [step, setStep] = useState<WizardStep>("config");
  const [jobId, setJobId] = useState("");

  // Form state.
  const [sourceClusterId, setSourceClusterId] = useState("");
  const [targetClusterId, setTargetClusterId] = useState("");
  const [sourceNode, setSourceNode] = useState("");
  const [targetNode, setTargetNode] = useState("");
  const [vmid, setVmid] = useState("");
  const [vmType, setVmType] = useState<VMType>("qemu");
  const [migrationType, setMigrationType] =
    useState<MigrationType>("intra-cluster");
  const [online, setOnline] = useState(false);
  const [bwlimit, setBwlimit] = useState("");
  const [deleteSource, setDeleteSource] = useState(false);
  // This wizard is live-only — it hardcodes migration_mode "live" and never
  // moves disks — so deleting the source only means anything across clusters,
  // where it destroys the source guest. Named once so the control's visibility
  // and the value actually sent cannot drift apart.
  const showDeleteSource = migrationType === "cross-cluster";
  const [targetVmid, setTargetVmid] = useState("");
  const [storageMap, setStorageMap] = useState<Record<string, string>>({});
  const [networkMap, setNetworkMap] = useState<Record<string, string>>({});
  // Across clusters: Proxmox's allow-new-uid, off by default.
  const [allowNewUID, setAllowNewUID] = useState(false);

  // Data hooks
  const { data: clusters } = useClusters();
  const targetNodeClusterId =
    migrationType === "cross-cluster" ? targetClusterId : sourceClusterId;
  const { data: sourceNodes } = useClusterNodes(sourceClusterId);
  const { data: targetNodes } = useClusterNodes(targetNodeClusterId);
  // allow-new-uid exists only where the guest keeps a uid: from 9.2.33 on.
  const offersNewUID =
    migrationType === "cross-cluster" &&
    isNodePVEAtLeast(
      sourceNodes?.find((n) => n.name === sourceNode)?.pve_version ?? "",
      PVE_NODE_FEATURES.GUEST_IDENTITY,
    );
  const { data: sourceStorage } = useClusterStorage(sourceClusterId);
  const { data: targetStorage } = useClusterStorage(
    migrationType === "cross-cluster" ? targetClusterId : "",
  );
  const { data: sourceBridges } = useNodeBridges(
    migrationType === "cross-cluster" ? sourceClusterId : "",
    migrationType === "cross-cluster" ? sourceNode : "",
  );
  const { data: targetBridges } = useNodeBridges(
    migrationType === "cross-cluster" ? targetClusterId : "",
    migrationType === "cross-cluster" ? targetNode : "",
  );
  // A container has no live migration: as in Proxmox's Migrate window, a
  // running one moves in restart mode (restart=1), any other offline.
  // The state is read from the guest list (view:vm). Until that read has
  // named the container's state the mode is unknown, never "offline": Create
  // would send a running container offline.
  // The container list (view:container), so a role without view:vm can still
  // migrate a container.
  const {
    data: sourceGuests,
    isPending: guestsPending,
    isError: guestsFailed,
  } = useClusterContainers(vmType === "lxc" ? sourceClusterId : "");
  const listedStatus =
    vmType === "lxc"
      ? sourceGuests?.find((g) => g.vmid === parseInt(vmid, 10))?.status
      : undefined;
  // A suspended container moves offline, as the stopped container it is.
  const containerStatus =
    listedStatus === undefined ? undefined : containerState(listedStatus);
  // Why the mode is not known, for the line under it; none while no VMID is typed.
  const unknownReason =
    vmid === "" || sourceClusterId === ""
      ? ""
      : guestsFailed
        ? "migrateModeDenied"
        : guestsPending
          ? "migrateModeLoading"
          : "migrateModeUnknown";
  const containerRunning = containerStatus === "running";
  const containerStateUnknown =
    vmType === "lxc" &&
    containerStatus !== "running" &&
    containerStatus !== "stopped";

  // Mutation hooks
  const createMutation = useCreateMigration();
  const checkMutation = useRunPreFlightCheck();
  const executeMutation = useExecuteMigration();
  const { data: job } = useMigrationJob(jobId);

  // Deduplicate storage pools by name
  const uniqueSourceStorage = sourceStorage
    ? Array.from(new Map(sourceStorage.map((s) => [s.storage, s])).values())
    : [];
  // Only a store that takes the guest's volumes, as in Proxmox's Migrate window.
  const uniqueTargetStorage = targetStorage
    ? Array.from(
        new Map(
          targetStorage
            .filter((s) =>
              contentAllows(s.content, vmType === "lxc" ? "ct-vol" : "vm-vol"),
            )
            .map((s) => [s.storage, s]),
        ).values(),
      )
    : [];

  function resetForm() {
    setStep("config");
    setJobId("");
    setSourceClusterId("");
    setTargetClusterId("");
    setSourceNode("");
    setTargetNode("");
    setVmid("");
    setVmType("qemu");
    setMigrationType("intra-cluster");
    setOnline(false);
    setBwlimit("");
    setDeleteSource(false);
    setTargetVmid("");
    setStorageMap({});
    setNetworkMap({});
    setAllowNewUID(false);
  }

  function handleCreate() {
    const req: CreateMigrationRequest = {
      source_cluster_id: sourceClusterId,
      target_cluster_id:
        migrationType === "intra-cluster" ? sourceClusterId : targetClusterId,
      source_node: sourceNode,
      target_node: targetNode,
      vmid: parseInt(vmid, 10),
      vm_type: vmType,
      migration_type: migrationType,
      migration_mode: "live",
      storage_map: migrationType === "cross-cluster" ? storageMap : {},
      network_map: migrationType === "cross-cluster" ? networkMap : {},
      online: vmType === "lxc" ? containerRunning : online,
      bwlimit_kib: bwlimitKib,
      delete_source: showDeleteSource && deleteSource,
      target_vmid: targetVmid ? parseInt(targetVmid, 10) : 0,
      target_storage: "",
      // Live-only wizard: never converts a disk format.
      disk_format: "",
    };

    // The session this was started in. The check is a write to the job the create
    // just made — it sets it to "checking", records the report and moves it on, to
    // pending or to failed — and needs manage:migration, not ownership of the job:
    // sent after the session changed hands it would run as whoever is signed in
    // next, on the previous user's job.
    const ended = sessionScope();
    // A failure of either is reported by the app's error toast.
    createMutation.mutateAsync(req).then(
      (created) => {
        if (ended()) return;
        setJobId(created.id);
        checkMutation.mutateAsync(created.id).then(
          () => {
            setStep("preflight");
          },
          () => undefined,
        );
      },
      () => undefined,
    );
  }

  function handleExecute() {
    executeMutation
      .mutateAsync({ id: jobId, allowNewUID: offersNewUID && allowNewUID })
      .then(
        () => {
          setStep("progress");
        },
        () => undefined, // reported by the app's error toast
      );
  }

  function updateStorageMapping(sourcePool: string, targetPool: string) {
    setStorageMap((prev) => ({ ...prev, [sourcePool]: targetPool }));
  }

  function updateNetworkMapping(sourceBridge: string, targetBridge: string) {
    setNetworkMap((prev) => ({ ...prev, [sourceBridge]: targetBridge }));
  }

  // Auto-select best target node (lowest combined CPU + memory usage)
  const targetClusterMetrics = useClusterMetrics(targetNodeClusterId);
  const availableTargetNodes = targetNodes?.filter(
    (n) => migrationType === "cross-cluster" || n.name !== sourceNode,
  );

  useEffect(() => {
    if (!availableTargetNodes || availableTargetNodes.length === 0) return;
    if (targetNode.length > 0) return;

    const nodeMetrics = targetClusterMetrics?.nodeMetrics;
    let bestNode = "";
    let bestScore = Infinity;

    for (const node of availableTargetNodes) {
      if (node.status !== "online") continue;
      const live = nodeMetrics?.get(node.id);
      const cpu = live?.cpuPercent ?? 50;
      const mem = live?.memPercent ?? 50;
      const score = cpu + mem;
      if (score < bestScore) {
        bestScore = score;
        bestNode = node.name;
      }
    }
    if (bestNode === "") {
      const firstOnline = availableTargetNodes.find(
        (n) => n.status === "online",
      );
      if (firstOnline) bestNode = firstOnline.name;
    }
    if (bestNode !== "") setTargetNode(bestNode);
  }, [
    availableTargetNodes,
    targetClusterMetrics?.nodeMetrics,
    targetNode.length,
  ]);

  const { value: bwlimitKib, invalid: bwlimitInvalid } = parseBwlimit(bwlimit);

  const isFormValid =
    !bwlimitInvalid &&
    !containerStateUnknown &&
    sourceClusterId &&
    sourceNode &&
    vmid &&
    (migrationType === "intra-cluster"
      ? targetNode.length > 0
      : targetClusterId.length > 0);

  return (
    <Dialog
      open={open}
      onOpenChange={(v) => {
        setOpen(v);
        if (!v) resetForm();
      }}
    >
      <DialogTrigger asChild>
        <Button>
          <Plus className="mr-2 h-4 w-4" />
          New migration
        </Button>
      </DialogTrigger>
      <DialogContent className="max-w-xl">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2">
            <ArrowLeftRight className="h-5 w-5" />
            {step === "config" && "Create migration job"}
            {step === "preflight" && "Pre-flight checks"}
            {step === "progress" && "Migration progress"}
          </DialogTitle>
        </DialogHeader>

        {step === "config" && (
          <div className="space-y-4">
            {/* Migration Type */}
            <div className="space-y-2">
              <Label htmlFor="migrate-wizard-type">Migration type</Label>
              <Select
                value={migrationType}
                onValueChange={(v) => {
                  setMigrationType(v as MigrationType);
                  setTargetNode("");
                  setStorageMap({});
                }}
              >
                <SelectTrigger id="migrate-wizard-type">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="intra-cluster">
                    Within the source cluster
                  </SelectItem>
                  <SelectItem value="cross-cluster">
                    To another cluster
                  </SelectItem>
                </SelectContent>
              </Select>
            </div>

            {/* Source Cluster */}
            <div className="space-y-2">
              <Label htmlFor="migrate-wizard-source-cluster">
                Source cluster
              </Label>
              <Select
                value={sourceClusterId}
                onValueChange={(v) => {
                  setSourceClusterId(v);
                  setSourceNode("");
                  setTargetNode("");
                  setStorageMap({});
                }}
              >
                <SelectTrigger id="migrate-wizard-source-cluster">
                  <SelectValue placeholder="Select source cluster" />
                </SelectTrigger>
                <SelectContent>
                  {clusters?.map((c) => (
                    <SelectItem key={c.id} value={c.id}>
                      {c.name}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>

            {/* Target Cluster (cross-cluster only) */}
            {migrationType === "cross-cluster" && (
              <div className="space-y-2">
                <Label htmlFor="migrate-wizard-target-cluster">
                  Target cluster
                </Label>
                <Select
                  value={targetClusterId}
                  onValueChange={(v) => {
                    setTargetClusterId(v);
                    setTargetNode("");
                    setStorageMap({});
                  }}
                >
                  <SelectTrigger id="migrate-wizard-target-cluster">
                    <SelectValue placeholder="Select target cluster" />
                  </SelectTrigger>
                  <SelectContent>
                    {clusters
                      ?.filter((c) => c.id !== sourceClusterId)
                      .map((c) => (
                        <SelectItem key={c.id} value={c.id}>
                          {c.name}
                        </SelectItem>
                      ))}
                  </SelectContent>
                </Select>
              </div>
            )}

            {/* VM Info */}
            <div className="grid grid-cols-3 gap-3">
              <div className="space-y-2">
                <Label htmlFor="migrate-wizard-vmid">VMID</Label>
                <Input
                  id="migrate-wizard-vmid"
                  type="number"
                  value={vmid}
                  onChange={(e) => {
                    setVmid(e.target.value);
                  }}
                  placeholder="100"
                />
              </div>
              <div className="space-y-2">
                <Label htmlFor="migrate-wizard-guest-type">Type</Label>
                <Select
                  value={vmType}
                  onValueChange={(v) => {
                    setVmType(v as VMType);
                    // A pick the new type's content filter does not offer.
                    setStorageMap({});
                  }}
                >
                  <SelectTrigger id="migrate-wizard-guest-type">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="qemu">QEMU VM</SelectItem>
                    <SelectItem value="lxc">LXC container</SelectItem>
                  </SelectContent>
                </Select>
              </div>
              {migrationType === "cross-cluster" && (
                <div className="space-y-2">
                  <Label htmlFor="migrate-wizard-target-vmid">
                    Target VMID
                  </Label>
                  <Input
                    id="migrate-wizard-target-vmid"
                    type="number"
                    value={targetVmid}
                    onChange={(e) => {
                      setTargetVmid(e.target.value);
                    }}
                    placeholder="Auto"
                  />
                </div>
              )}
            </div>

            {/* Source / Target Node */}
            <div className="grid grid-cols-2 gap-3">
              <div className="space-y-2">
                <Label htmlFor="migrate-wizard-source-node">Source node</Label>
                <Select
                  value={sourceNode}
                  onValueChange={setSourceNode}
                  disabled={sourceClusterId.length === 0}
                >
                  <SelectTrigger id="migrate-wizard-source-node">
                    <SelectValue placeholder="Select source node" />
                  </SelectTrigger>
                  <SelectContent>
                    {sourceNodes?.map((n) => (
                      <SelectItem key={n.id} value={n.name}>
                        {n.name}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
              <div className="space-y-2">
                <Label htmlFor="migrate-wizard-target-node">Target node</Label>
                <Select
                  value={targetNode}
                  onValueChange={setTargetNode}
                  disabled={targetNodeClusterId.length === 0}
                >
                  <SelectTrigger id="migrate-wizard-target-node">
                    <SelectValue placeholder="Select target node" />
                  </SelectTrigger>
                  <SelectContent>
                    {availableTargetNodes?.map((n) => {
                      const live = targetClusterMetrics?.nodeMetrics.get(n.id);
                      const cpuLabel = live
                        ? `${String(Math.round(live.cpuPercent))}%`
                        : null;
                      const memLabel = live
                        ? `${String(Math.round(live.memPercent))}%`
                        : null;
                      return (
                        <SelectItem key={n.id} value={n.name}>
                          <span className="flex items-center gap-2">
                            {n.name}
                            {n.status !== "online" && (
                              <span className="text-muted-foreground">
                                ({n.status})
                              </span>
                            )}
                            {cpuLabel && memLabel && (
                              <span className="text-[10px] text-muted-foreground">
                                CPU {cpuLabel} · Mem {memLabel}
                              </span>
                            )}
                          </span>
                        </SelectItem>
                      );
                    })}
                  </SelectContent>
                </Select>
                <p className="text-[11px] text-muted-foreground">
                  The least loaded node is picked for you.
                </p>
              </div>
            </div>

            {/* Storage Mapping (cross-cluster only) */}
            {migrationType === "cross-cluster" &&
              targetClusterId.length > 0 &&
              uniqueSourceStorage.length > 0 && (
                <div className="space-y-2">
                  <Label>Storage mapping</Label>
                  <div className="space-y-2 rounded-md border p-3">
                    {uniqueSourceStorage.map((src) => (
                      <div
                        key={src.storage}
                        className="grid grid-cols-[1fr_auto_1fr] items-center gap-2"
                      >
                        <span className="truncate text-sm">
                          {src.storage} ({src.type})
                        </span>
                        <ArrowLeftRight className="h-3 w-3 text-muted-foreground" />
                        <Select
                          value={storageMap[src.storage] ?? ""}
                          onValueChange={(v) => {
                            updateStorageMapping(src.storage, v);
                          }}
                        >
                          <SelectTrigger
                            className="h-8 text-xs"
                            aria-label={`Target storage for ${src.storage}`}
                          >
                            <SelectValue placeholder="Same name" />
                          </SelectTrigger>
                          <SelectContent>
                            {uniqueTargetStorage.map((tgt) => (
                              <SelectItem key={tgt.storage} value={tgt.storage}>
                                {tgt.storage} ({tgt.type})
                              </SelectItem>
                            ))}
                          </SelectContent>
                        </Select>
                      </div>
                    ))}
                  </div>
                </div>
              )}

            {/* Network Mapping (cross-cluster only) */}
            {migrationType === "cross-cluster" &&
              targetClusterId.length > 0 &&
              targetNode.length > 0 &&
              sourceBridges &&
              sourceBridges.length > 0 && (
                <div className="space-y-2">
                  <Label>Network mapping</Label>
                  <div className="space-y-2 rounded-md border p-3">
                    {sourceBridges.map((src) => (
                      <div
                        key={src.iface}
                        className="grid grid-cols-[1fr_auto_1fr] items-center gap-2"
                      >
                        <span className="truncate text-sm">{src.iface}</span>
                        <ArrowLeftRight className="h-3 w-3 text-muted-foreground" />
                        <Select
                          value={networkMap[src.iface] ?? ""}
                          onValueChange={(v) => {
                            updateNetworkMapping(src.iface, v);
                          }}
                        >
                          <SelectTrigger
                            className="h-8 text-xs"
                            aria-label={`Target bridge for ${src.iface}`}
                          >
                            <SelectValue placeholder="Same name" />
                          </SelectTrigger>
                          <SelectContent>
                            {targetBridges?.map((tgt) => (
                              <SelectItem key={tgt.iface} value={tgt.iface}>
                                {tgt.iface}
                              </SelectItem>
                            ))}
                          </SelectContent>
                        </Select>
                      </div>
                    ))}
                  </div>
                </div>
              )}

            {/* Options */}
            <div className="space-y-3">
              {vmType === "lxc" ? (
                <div className="space-y-1">
                  <div className="flex items-center justify-between">
                    <span className="text-sm font-medium">
                      {t("migrateMode")}
                    </span>
                    <span className="text-sm">
                      {containerStateUnknown
                        ? unknownReason
                          ? t(unknownReason)
                          : "—"
                        : containerRunning
                          ? t("migrateModeRestart")
                          : t("migrateModeOffline")}
                    </span>
                  </div>
                  {containerRunning && (
                    <p className="text-[11px] text-muted-foreground">
                      {t("migrateModeRestartHint")}
                    </p>
                  )}
                </div>
              ) : (
                <div className="flex items-center justify-between">
                  <Label htmlFor="migrate-wizard-online">Live migration</Label>
                  <Switch
                    id="migrate-wizard-online"
                    checked={online}
                    onCheckedChange={setOnline}
                  />
                </div>
              )}
              {offersNewUID && (
                <div className="flex items-center justify-between gap-4">
                  <Label htmlFor="migrate-wizard-new-uid">
                    {t("migrateAllowNewUID")}
                  </Label>
                  <Switch
                    id="migrate-wizard-new-uid"
                    checked={allowNewUID}
                    onCheckedChange={setAllowNewUID}
                  />
                </div>
              )}
              {/* Live-only wizard: no disks change storage, so no format. */}
              <DiskMoveOptions
                idPrefix="migrate-wizard"
                hideFormat
                bwlimit={bwlimit}
                onBwlimitChange={setBwlimit}
                deleteSource={deleteSource}
                onDeleteSourceChange={setDeleteSource}
                deleteSourceLabel="Delete source after migration"
                hideDeleteSource={!showDeleteSource}
              />
            </div>

            <Button
              onClick={handleCreate}
              disabled={!isFormValid || createMutation.isPending}
              className="w-full"
            >
              {createMutation.isPending || checkMutation.isPending ? (
                <>
                  <Loader2 className="mr-2 h-4 w-4 animate-spin" />
                  Running pre-flight checks...
                </>
              ) : (
                "Run pre-flight checks"
              )}
            </Button>
          </div>
        )}

        {step === "preflight" && job && (
          <div className="space-y-4">
            {job.check_results ? (
              <>
                <div className="space-y-2">
                  {job.check_results.checks.map((check, i) => (
                    <div
                      key={i}
                      className="flex items-start gap-2 rounded-md border p-3"
                    >
                      {severityIcon[check.severity]}
                      <div>
                        <p className="text-sm font-medium">
                          {checkLabel(check.name)}
                        </p>
                        <p className="text-xs text-muted-foreground">
                          {check.message}
                        </p>
                      </div>
                    </div>
                  ))}
                </div>
                <div className="flex gap-2">
                  {job.check_results.passed ? (
                    <Button
                      onClick={handleExecute}
                      disabled={executeMutation.isPending}
                      className="flex-1"
                    >
                      {executeMutation.isPending ? (
                        <Loader2 className="mr-2 h-4 w-4 animate-spin" />
                      ) : null}
                      Execute migration
                    </Button>
                  ) : (
                    <p className="text-sm text-red-500">
                      Pre-flight checks failed. Fix issues and create a new job.
                    </p>
                  )}
                  <Button
                    variant="outline"
                    onClick={() => {
                      setOpen(false);
                      resetForm();
                    }}
                  >
                    Close
                  </Button>
                </div>
              </>
            ) : (
              <div className="flex items-center gap-2">
                <Loader2 className="h-4 w-4 animate-spin" />
                <p className="text-sm">Running checks...</p>
              </div>
            )}
          </div>
        )}

        {step === "progress" && job && (
          <div className="space-y-4">
            <div className="flex items-center justify-between">
              <span className="text-sm font-medium">Status</span>
              <MigrationStatusText status={job.status} />
            </div>
            {(job.status === "pending" || job.status === "migrating") && (
              <div className="space-y-2">
                {/* A sliver even at 0%, so a job that just started is not
                    an empty track. */}
                <UsageBar percent={Math.max(job.progress * 100, 5)} progress />
                <p className="text-center text-xs text-muted-foreground">
                  {job.status === "pending"
                    ? "Starting migration..."
                    : "Migration in progress..."}
                </p>
              </div>
            )}
            {job.status === "completed" && (
              <p className="text-sm">Migration completed successfully.</p>
            )}
            {job.status === "failed" && (
              <p className="text-sm text-red-700 dark:text-red-400">
                Migration failed: {job.error_message}
              </p>
            )}
            <Button
              variant="outline"
              onClick={() => {
                setOpen(false);
                resetForm();
              }}
            >
              Close
            </Button>
          </div>
        )}
      </DialogContent>
    </Dialog>
  );
}
