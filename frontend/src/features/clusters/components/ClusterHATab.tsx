import { useState, useMemo } from "react";
import { Badge } from "@/components/ui/badge";
import { Panel } from "@/components/page/Panel";
import { Stat, StatStrip } from "@/components/page/StatStrip";
import { Button } from "@/components/ui/button";
import { Tabs, TabsContent } from "@/components/ui/tabs";
import { Segmented } from "@/components/ui/segmented";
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
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Textarea } from "@/components/ui/textarea";
import { Switch } from "@/components/ui/switch";
import { Checkbox } from "@/components/ui/checkbox";
import { Skeleton } from "@/components/ui/skeleton";
import {
  AlertTriangle,
  Check,
  Loader2,
  MoveRight,
  Pencil,
  Plus,
  RefreshCw,
  Trash2,
} from "lucide-react";
import { useAuth } from "@/hooks/useAuth";
import { usePermissions } from "@/hooks/usePermissions";
import { usePinnedRead } from "@/hooks/usePinnedRead";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { ApiClientError } from "@/lib/api-client";
import { describeError } from "@/lib/api-error";
import { ConfirmDeleteDialog } from "@/components/ConfirmDeleteDialog";
import {
  useHAResources,
  useHAGroups,
  useHAStatus,
  useHARules,
  useHAManagerStatus,
  useUpdateHAResource,
  useDeleteHAResource,
  useCreateHAGroup,
  useUpdateHAGroup,
  useDeleteHAGroup,
  useUpdateHARule,
  useDeleteHARule,
  HA_RESOURCE_DEFAULTS,
  haResourceHasFailback,
  parseNodePriorities,
  serializeNodePriorities,
  type HAStatusEntry,
  type HAResource,
  type HAGroup,
  type HARuleEntry,
} from "@/features/ha/api/ha-queries";
import {
  EditHAResourceForm,
  HAResourceForm,
} from "@/features/ha/components/HAResourceForm";
import {
  EditHARuleForm,
  HARuleForm,
} from "@/features/ha/components/HARuleForm";
import { HARuleErrorsDialog } from "@/features/ha/components/HARuleErrorsDialog";
import {
  HAMotionDialog,
  type HAMotionTarget,
} from "@/features/ha/components/HAMotionDialog";
import { NodePriorityGrid } from "@/features/ha/components/NodePriorityGrid";
import { HAMaintenanceCard } from "@/features/ha/components/HAMaintenanceCard";
import { useClusterVMs, useClusterNodes } from "../api/cluster-queries";
import { clusterHistories } from "@/features/history/lib/cluster-histories";
import { ClusterHistoryButton } from "@/features/history/components/ClusterHistoryButton";
import { HistoryTabContent } from "@/features/history/components/HistoryTab";
import { useCanViewHistory } from "@/features/history/hooks/useCanViewHistory";
import type { NodeResponse, VMResponse } from "@/types/api";
import {
  everyNodeAtLeast,
  isPVEAtLeast,
  isPVEVersionKnown,
  PVE_FEATURES,
  PVE_NODE_FEATURES,
} from "@/lib/pve-version";
import { DateTime } from "@/components/DateTime";
import { useTranslation } from "react-i18next";

interface ClusterHATabProps {
  clusterId: string;
  pveVersion: string;
}

function ErrorBanner({
  error,
  prefix,
}: {
  error: Error;
  /** What the failed read leaves out, said ahead of the reason. */
  prefix?: string;
}) {
  const message = error.message || "Failed to load data";
  const isForbidden =
    message.includes("403") ||
    message.toLowerCase().includes("permission") ||
    message.toLowerCase().includes("forbidden");
  return (
    <p className="flex items-start gap-2 text-sm text-amber-700 dark:text-amber-400">
      <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0" />
      <span>
        {prefix !== undefined && `${prefix} `}
        {isForbidden
          ? "Permission denied. You may need to log out and back in for new RBAC permissions to take effect."
          : message}
      </span>
    </p>
  );
}

function statusBadge(status: string) {
  switch (status) {
    case "active":
    case "started":
    case "online":
      return <Badge variant="healthy">{status}</Badge>;
    case "stopped":
    case "disabled":
    case "offline":
      return <Badge variant="secondary">{status}</Badge>;
    case "error":
    case "fence":
    case "recovery":
      return <Badge variant="destructive">{status}</Badge>;
    case "ignored":
      return <Badge variant="outline">{status}</Badge>;
    default:
      return <Badge variant="secondary">{status}</Badge>;
  }
}

/** Categorize HA status entries by their type field.
 *  Proxmox returns: master, quorum, fencing, lrm (per-node), service */
function categorizeStatus(entries: HAStatusEntry[]) {
  let manager: HAStatusEntry | undefined;
  let quorum: HAStatusEntry | undefined;
  let fencing: HAStatusEntry | undefined;
  const nodes: HAStatusEntry[] = [];
  const services: HAStatusEntry[] = [];

  for (const e of entries) {
    switch (e.type) {
      case "master":
        manager = e;
        break;
      case "quorum":
        quorum = e;
        break;
      case "fencing":
        fencing = e;
        break;
      case "lrm":
        nodes.push(e);
        break;
      case "service":
        services.push(e);
        break;
      default:
        if (e.sid) services.push(e);
        break;
    }
  }

  return { manager, quorum, fencing, nodes, services };
}

const HA_STATES = ["started", "stopped", "disabled", "ignored"] as const;

/** The views of the tab, in the order the switch shows them. */
const HA_VIEWS = [
  { value: "status", label: "Status" },
  { value: "resources", label: "Resources" },
  { value: "groups", label: "Groups / Rules" },
] as const;

/** A row's icon buttons: quiet until pointed at, the delete red only then. */
const ROW_ACTION = "text-muted-foreground hover:text-foreground";
const ROW_DELETE = "text-muted-foreground hover:text-destructive";

function vmToSID(vm: VMResponse): string {
  return `${vm.type === "lxc" ? "ct" : "vm"}:${String(vm.vmid)}`;
}

export function ClusterHATab({ clusterId, pveVersion }: ClusterHATabProps) {
  const { t } = useTranslation("clusters");
  const { canManage } = useAuth();
  // Moving a resource, or setting its requested state, is the guest's own
  // execute permission as well as manage:ha.
  const { canExecute } = usePermissions();
  // PVE 9 deprecated HA groups in favor of node-affinity rules and soft-disables
  // the groups write API once migrated. Gate group creation/editing accordingly.
  const groupsDeprecated = isPVEAtLeast(pveVersion, PVE_FEATURES.HA_RULES);
  // The version is "" until the cluster query resolves, and on a cluster that
  // never synced. That is its own state, not PVE 8: read as PVE 8 it offered
  // group writes a migrated PVE 9 cluster refuses, and told a PVE 9 cluster it
  // was too old for rules. Group writes and that message wait for a version.
  const versionKnown = isPVEVersionKnown(pveVersion);
  // Group create and edit exist only before PVE 9 migrated groups to rules.
  const groupWritesAllowed = versionKnown && !groupsDeprecated;
  // The same boundary from the other side: a resource has a failback of its
  // own only from PVE 9, where it took over from the group's nofailback.
  const resourceFailback = haResourceHasFailback(pveVersion);
  const resourcesQuery = useHAResources(clusterId);
  const groupsQuery = useHAGroups(clusterId);
  const rulesQuery = useHARules(clusterId);
  const statusQuery = useHAStatus(clusterId);
  const managerStatusQuery = useHAManagerStatus(clusterId);
  const vmsQuery = useClusterVMs(clusterId);
  const nodesQuery = useClusterNodes(clusterId);

  const updateResource = useUpdateHAResource(clusterId);
  const deleteResource = useDeleteHAResource(clusterId);
  const createGroup = useCreateHAGroup(clusterId);
  const deleteGroup = useDeleteHAGroup(clusterId);
  const updateRule = useUpdateHARule(clusterId);
  const deleteRule = useDeleteHARule(clusterId);

  const [mutationError, setMutationError] = useState<string | null>(null);

  // The panels are Radix tab panels, so only the view on show is mounted;
  // the switch above them is what picks it.
  const [view, setView] = useState("status");
  const history = clusterHistories.ha(clusterId);
  const canHistory = useCanViewHistory(
    history.permission,
    history.target.clusterId === null,
  );
  const shown = view === "history" && !canHistory ? "status" : view;

  // --- Resource dialog state ---
  const [resCreateOpen, setResCreateOpen] = useState(false);
  const [resEditing, setResEditing] = useState<HAResource | null>(null);
  const [resMoving, setResMoving] = useState<HAMotionTarget | null>(null);

  // --- Group dialog state ---
  const [grpCreateOpen, setGrpCreateOpen] = useState(false);
  const [grpName, setGrpName] = useState("");
  const [grpNodes, setGrpNodes] = useState<Map<string, number>>(
    () => new Map(),
  );
  const [grpRestricted, setGrpRestricted] = useState(false);
  const [grpNoFailback, setGrpNoFailback] = useState(false);
  const [grpComment, setGrpComment] = useState("");
  const [grpEditing, setGrpEditing] = useState<HAGroup | null>(null);
  // The tab shows a failure in its banner (the hooks opt out of the app's
  // toast), and one that lands after it was left is toasted instead. A group
  // save is told apart by its dialog, as its success closes and clears it.
  const settle = useSaveOutcome();
  const settleGroupCreate = useSaveOutcome(grpCreateOpen);
  // A group save's failure, shown in its dialog: the tab's banner is behind
  // the modal, which stays open when the save fails.
  const [grpError, setGrpError] = useState<string | null>(null);
  const showGroupError = (err: unknown) => {
    setGrpError(describeError(err) || "Operation failed");
  };

  // --- Rule dialog state ---
  const [ruleCreateOpen, setRuleCreateOpen] = useState(false);
  const [ruleEditing, setRuleEditing] = useState<HARuleEntry | null>(null);
  // The rule whose feasibility errors are shown (Proxmox's RuleErrorsModal).
  const [errorsRule, setErrorsRule] = useState<HARuleEntry | null>(null);

  // --- Delete confirmations: a row's delete button only sets these ---
  const [pendingResource, setPendingResource] = useState<HAResource | null>(
    null,
  );
  // The resource delete's "Purge resource from referenced HA rules", ticked
  // as Proxmox's is for each delete.
  const [purgeRules, setPurgeRules] = useState(true);
  const [pendingRule, setPendingRule] = useState<HARuleEntry | null>(null);
  const [pendingGroup, setPendingGroup] = useState<HAGroup | null>(null);
  // A State pick that stops the guest only sets this; see handleQuickStateChange.
  const [pendingState, setPendingState] = useState<{
    sid: string;
    state: "stopped" | "disabled";
    resource: HAResource;
  } | null>(null);

  const existingHASIDs = useMemo(() => {
    const sids = new Set<string>();
    for (const r of resourcesQuery.data ?? []) sids.add(r.sid);
    return sids;
  }, [resourcesQuery.data]);

  const availableVMs = useMemo(() => {
    return (vmsQuery.data ?? []).filter(
      (vm) => !vm.template && !existingHASIDs.has(vmToSID(vm)),
    );
  }, [vmsQuery.data, existingHASIDs]);

  const allVMs = useMemo(() => {
    return (vmsQuery.data ?? []).filter((vm) => !vm.template);
  }, [vmsQuery.data]);
  const allNodes = nodesQuery.data ?? [];

  const vmNameBySID = useMemo(() => {
    const map = new Map<string, string>();
    for (const vm of vmsQuery.data ?? []) map.set(vmToSID(vm), vm.name);
    return map;
  }, [vmsQuery.data]);

  const handleMutationError = (err: unknown) => {
    const msg = err instanceof Error ? err.message : "Operation failed";
    setMutationError(msg);
    setTimeout(() => {
      setMutationError(null);
    }, 5000);
  };

  // The lists are not polled, and a guest start or stop rewrites resources.cfg,
  // so a grid control reads the list again and sends that read's digest. A
  // failed read keeps the one on screen, and a stale one is refused (409).
  const freshResourceDigest = async (res: HAResource) => {
    const read = await resourcesQuery.refetch();
    return read.data?.find((r) => r.sid === res.sid)?.digest ?? res.digest;
  };
  const freshRuleDigest = async (rule: HARuleEntry) => {
    const read = await rulesQuery.refetch();
    return read.data?.find((r) => r.rule === rule.rule)?.digest ?? rule.digest;
  };

  const handleResourceWriteError = (err: unknown) => {
    handleMutationError(err);
    // 404: the resource is already gone (a delete of it), so its row goes too.
    if (
      err instanceof ApiClientError &&
      (err.status === 409 || err.status === 404)
    ) {
      void resourcesQuery.refetch();
    }
  };

  const clearGroupForm = () => {
    setGrpName("");
    setGrpNodes(new Map());
    setGrpRestricted(false);
    setGrpNoFailback(false);
    setGrpComment("");
  };

  const handleCreateGroup = (e: React.SyntheticEvent) => {
    e.preventDefault();
    setGrpError(null);
    settleGroupCreate(
      createGroup.mutateAsync({
        group: grpName,
        nodes: serializeNodePriorities(grpNodes),
        ...(grpRestricted ? { restricted: 1 } : {}),
        ...(grpNoFailback ? { nofailback: 1 } : {}),
        ...(grpComment ? { comment: grpComment } : {}),
      }),
      {
        action: t("clusterHATabActions.creatingHAGroupGrpName", { grpName }),
        onSuccess: () => {
          setGrpCreateOpen(false);
          clearGroupForm();
        },
        onError: showGroupError,
      },
    );
  };

  // stopped and disabled make HA shut the guest down, so they confirm first;
  // started and ignored send at once.
  const handleQuickStateChange = (res: HAResource, state: string) => {
    const { sid } = res;
    if (state === "stopped" || state === "disabled") {
      setPendingState({ sid, state, resource: res });
      return;
    }
    settle(
      freshResourceDigest(res).then((digest) =>
        updateResource.mutateAsync({
          sid,
          state,
          ...(digest !== undefined ? { digest } : {}),
        }),
      ),
      {
        action: t("clusterHATabActions.settingSidToState", { sid, state }),
        onError: handleResourceWriteError,
      },
    );
  };

  // The switch sends a fresh read's digest (see freshResourceDigest); a stale
  // one is refused (409), and the list is read again.
  const handleQuickRuleDisable = (rule: HARuleEntry, disabled: boolean) => {
    settle(
      freshRuleDigest(rule).then((digest) =>
        updateRule.mutateAsync({
          rule: rule.rule,
          type: rule.type,
          disable: disabled ? 1 : 0,
          ...(digest !== undefined ? { digest } : {}),
        }),
      ),
      {
        action: disabled
          ? t("clusterHATabActions.disablingHARule", { rule: rule.rule })
          : t("clusterHATabActions.enablingHARule", { rule: rule.rule }),
        onError: (err) => {
          handleMutationError(err);
          if (err instanceof ApiClientError && err.status === 409) {
            void rulesQuery.refetch();
          }
        },
      },
    );
  };

  const handleDeleteResource = (sid: string, purge: boolean) => {
    settle(deleteResource.mutateAsync({ sid, purge }), {
      action: t("clusterHATabActions.removingSidFromHA", { sid }),
      onError: handleResourceWriteError,
    });
  };

  const handleDeleteGroup = (group: string) => {
    settle(deleteGroup.mutateAsync(group), {
      action: t("clusterHATabActions.deletingHAGroupGroup", { group }),
      onError: handleMutationError,
    });
  };

  const handleDeleteRule = (rule: string) => {
    settle(deleteRule.mutateAsync(rule), {
      action: t("clusterHATabActions.deletingHARuleRule", { rule }),
      onError: handleMutationError,
    });
  };

  const {
    manager,
    quorum,
    fencing,
    nodes: nodeEntries,
    services: serviceEntries,
  } = categorizeStatus(statusQuery.data ?? []);
  const statusEntries = statusQuery.data ?? [];
  // The resources route is the raw config, with no node or live state; as in
  // Proxmox's grid, those come from status/current's service rows.
  const serviceBySID = new Map<string, HAStatusEntry>();
  for (const s of serviceEntries) if (s.sid) serviceBySID.set(s.sid, s);

  const hasRules = (rulesQuery.data ?? []).length > 0;
  // HA rules arrived with PVE 9.0 (pve-ha-manager 5.0.2; 4.0.x has no
  // API2/HA/Rules.pm). Not the rules query's success: PVE 8 answers the rules
  // path with 501, which the backend's ListRules turns into an empty 200, so
  // success alone offered "Add Rule" on a cluster where every save fails.
  const rulesSupported = isPVEAtLeast(pveVersion, PVE_FEATURES.HA_RULES);
  const hasGroups = (groupsQuery.data ?? []).length > 0;
  // A resource's auto-rebalance (PVE 9.2), or one stored on a resource.
  const autoRebalanceColumn =
    isPVEAtLeast(pveVersion, PVE_FEATURES.HA_AUTO_REBALANCE) ||
    (resourcesQuery.data ?? []).some((r) => r["auto-rebalance"] !== undefined);
  // purge arrived on the node that answers the delete (pve-ha-manager 5.0.7):
  // offered when no node is known to be older.
  const purgeOffered = everyNodeAtLeast(
    allNodes.map((n) => n.pve_version),
    PVE_NODE_FEATURES.HA_RESOURCE_PURGE,
  );

  return (
    <Tabs value={shown} onValueChange={setView}>
      {mutationError && (
        <div className="mb-4 flex items-center gap-2 rounded-[10px] bg-destructive/10 px-[18px] py-3 text-sm text-destructive">
          <AlertTriangle className="h-4 w-4 shrink-0" />
          <span>{mutationError}</span>
        </div>
      )}
      <Segmented
        aria-label="HA view"
        size="md"
        value={shown}
        onValueChange={setView}
        options={[
          ...HA_VIEWS,
          ...(canHistory ? [{ value: "history", label: "History" }] : []),
        ]}
      />

      {/* Each panel is named by its view: a dialog whose opener is gone
          when it closes (a deleted row) sends focus to the panel. */}
      <TabsContent
        value="status"
        aria-label="Status"
        aria-labelledby={undefined}
        className="mt-4 space-y-4"
      >
        {statusQuery.isLoading && (
          <div className="space-y-4">
            <Skeleton className="h-24 w-full" />
            <Skeleton className="h-32 w-full" />
          </div>
        )}
        {statusQuery.isError && (
          <Panel>
            <ErrorBanner error={statusQuery.error} />
          </Panel>
        )}
        {!statusQuery.isLoading && !statusQuery.isError && (
          <>
            <Panel
              flush
              title="Manager and quorum"
              aside={
                statusEntries.length === 0
                  ? "No HA status available. HA may not be configured for this cluster."
                  : undefined
              }
            >
              <HAStatusStrip
                manager={manager}
                quorum={quorum}
                nodes={nodeEntries}
                services={serviceEntries}
              />
            </Panel>

            <HAMaintenanceCard
              clusterId={clusterId}
              pveVersion={pveVersion}
              fencing={fencing}
            />

            {nodeEntries.length > 0 && (
              <Panel
                flush
                title="Node status"
                aside={String(nodeEntries.length)}
              >
                <Table>
                  <TableHeader>
                    <TableRow>
                      <TableHead>Node</TableHead>
                      <TableHead>Status</TableHead>
                      <TableHead>CRM state</TableHead>
                      <TableHead>Timestamp</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {nodeEntries.map((n) => (
                      <TableRow key={n.id}>
                        <TableCell className="font-medium">
                          {n.node ?? n.id.replace("lrm:", "")}
                        </TableCell>
                        <TableCell>
                          {n.status.includes("maintenance") ? (
                            <Badge variant="warning">Maintenance</Badge>
                          ) : (
                            statusBadge(
                              n.status.includes("active") ? "active" : n.status,
                            )
                          )}
                          {/* Proxmox's spinner on the row: an enable or
                              disable of maintenance the CRM has yet to take. */}
                          {n["maintenance-request-queued"] === true && (
                            <span
                              className="ml-1.5 inline-flex items-center gap-1 text-xs text-muted-foreground"
                              title="A maintenance request for this node waits for the HA manager"
                            >
                              <Loader2 className="h-3 w-3 animate-spin" />
                              pending
                            </span>
                          )}
                        </TableCell>
                        <TableCell>
                          {n.crm_state ??
                            (n.status.includes("active")
                              ? "active"
                              : (n.state ?? "—"))}
                        </TableCell>
                        <TableCell className="text-xs text-muted-foreground">
                          <DateTime
                            value={n.timestamp ? n.timestamp * 1000 : null}
                          />
                        </TableCell>
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
              </Panel>
            )}

            {serviceEntries.length > 0 && (
              <Panel
                flush
                title="Active services"
                aside={String(serviceEntries.length)}
              >
                <Table>
                  <TableHeader>
                    <TableRow>
                      <TableHead>Service</TableHead>
                      <TableHead>Node</TableHead>
                      <TableHead>State</TableHead>
                      <TableHead>Request state</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {serviceEntries.map((s) => (
                      <TableRow key={s.sid ?? s.id}>
                        <TableCell>
                          <span className="font-mono text-sm">
                            {s.sid ?? s.id}
                          </span>
                          {s.sid && vmNameBySID.get(s.sid) && (
                            <span className="ml-2 text-muted-foreground">
                              {vmNameBySID.get(s.sid)}
                            </span>
                          )}
                        </TableCell>
                        <TableCell>{s.node ?? "—"}</TableCell>
                        <TableCell>
                          {statusBadge(s.state ?? s.status)}
                        </TableCell>
                        <TableCell>{s.request_state ?? "—"}</TableCell>
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
              </Panel>
            )}

            {managerStatusQuery.data && (
              <Panel title="Manager details">
                {/* Raw, for diagnosis: folded away until it is wanted. */}
                <details className="text-sm">
                  <summary className="cursor-pointer text-muted-foreground hover:text-foreground">
                    The manager&apos;s status as Proxmox reports it
                  </summary>
                  <pre className="mt-3 max-h-80 overflow-auto rounded-md bg-foreground/[0.05] p-3 font-mono text-xs">
                    {JSON.stringify(managerStatusQuery.data, null, 2)}
                  </pre>
                </details>
              </Panel>
            )}
          </>
        )}
      </TabsContent>

      <TabsContent
        value="resources"
        aria-label="Resources"
        aria-labelledby={undefined}
        className="mt-4"
      >
        <Panel
          flush
          title="HA resources"
          aside={
            resourcesQuery.data && resourcesQuery.data.length > 0
              ? String(resourcesQuery.data.length)
              : undefined
          }
          actions={
            canManage("ha") ? (
              <Dialog open={resCreateOpen} onOpenChange={setResCreateOpen}>
                <DialogTrigger asChild>
                  <Button size="sm">
                    <Plus className="mr-2 h-4 w-4" />
                    Add resource
                  </Button>
                </DialogTrigger>
                <DialogContent className="max-w-md">
                  <DialogHeader>
                    <DialogTitle>Add HA resource</DialogTitle>
                  </DialogHeader>
                  <HAResourceForm
                    mode="create"
                    clusterId={clusterId}
                    pveVersion={pveVersion}
                    availableVMs={availableVMs}
                    onSuccess={() => {
                      setResCreateOpen(false);
                    }}
                  />
                </DialogContent>
              </Dialog>
            ) : undefined
          }
        >
          {resourcesQuery.isLoading && (
            <div className="px-[18px]">
              <Skeleton className="h-20 w-full" />
            </div>
          )}
          {resourcesQuery.isError && (
            <div className="px-[18px]">
              <ErrorBanner error={resourcesQuery.error} />
            </div>
          )}
          {/* The grid's State and Node come from the status read; a failed
              one is said here, not left as dashes. */}
          {statusQuery.isError && !resourcesQuery.isError && (
            <div className="px-[18px] pb-3">
              <ErrorBanner
                error={statusQuery.error}
                prefix="Couldn't read the HA status, so State and Node are unknown:"
              />
            </div>
          )}
          {!resourcesQuery.isLoading &&
            !resourcesQuery.isError &&
            (resourcesQuery.data && resourcesQuery.data.length > 0 ? (
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>Resource</TableHead>
                    <TableHead>State</TableHead>
                    <TableHead>Node</TableHead>
                    <TableHead>Request state</TableHead>
                    <TableHead>Group</TableHead>
                    <TableHead>Restart / relocate</TableHead>
                    {resourceFailback && <TableHead>Failback</TableHead>}
                    {autoRebalanceColumn && (
                      <TableHead>{t("clusterHATab.autoRebalance")}</TableHead>
                    )}
                    <TableHead>Comment</TableHead>
                    {canManage("ha") && (
                      <TableHead className="w-24">
                        <span className="sr-only">Actions</span>
                      </TableHead>
                    )}
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {resourcesQuery.data.map((res) => (
                    <TableRow key={res.sid}>
                      <TableCell>
                        <span className="font-mono text-sm">{res.sid}</span>
                        {vmNameBySID.get(res.sid) && (
                          <span className="ml-2 text-muted-foreground">
                            {vmNameBySID.get(res.sid)}
                          </span>
                        )}
                        <ClusterHistoryButton
                          history={clusterHistories.haResource(
                            clusterId,
                            res.sid,
                          )}
                          title={res.sid}
                        />
                      </TableCell>
                      <TableCell>
                        <LiveState service={serviceBySID.get(res.sid)} />
                      </TableCell>
                      <TableCell>
                        {serviceBySID.get(res.sid)?.node ?? "—"}
                      </TableCell>
                      <TableCell>
                        {canManage("ha") &&
                        canExecute(res.type === "ct" ? "container" : "vm") ? (
                          <Select
                            value={res.state || HA_RESOURCE_DEFAULTS.state}
                            onValueChange={(v) => {
                              handleQuickStateChange(res, v);
                            }}
                          >
                            <SelectTrigger className="h-7 w-28">
                              <SelectValue />
                            </SelectTrigger>
                            <SelectContent>
                              {HA_STATES.map((s) => (
                                <SelectItem key={s} value={s}>
                                  {s}
                                </SelectItem>
                              ))}
                            </SelectContent>
                          </Select>
                        ) : (
                          statusBadge(res.state || HA_RESOURCE_DEFAULTS.state)
                        )}
                      </TableCell>
                      <TableCell>{res.group || "—"}</TableCell>
                      <TableCell className="text-xs">
                        <ResourceSetting
                          value={res.max_restart}
                          fallback={HA_RESOURCE_DEFAULTS.max_restart}
                        />
                        {" / "}
                        <ResourceSetting
                          value={res.max_relocate}
                          fallback={HA_RESOURCE_DEFAULTS.max_relocate}
                        />
                      </TableCell>
                      {resourceFailback && (
                        <TableCell>
                          {(res.failback ?? HA_RESOURCE_DEFAULTS.failback) ===
                          0 ? (
                            <span className="text-muted-foreground">Off</span>
                          ) : (
                            "On"
                          )}
                          {res.failback === undefined && <DefaultMark />}
                        </TableCell>
                      )}
                      {autoRebalanceColumn && (
                        <TableCell>
                          {/* The config's value, else the status entry's,
                              which Proxmox fills with the default. */}
                          {(res["auto-rebalance"] ??
                            serviceBySID.get(res.sid)?.["auto-rebalance"] ??
                            HA_RESOURCE_DEFAULTS["auto-rebalance"]) === 0 ? (
                            <span className="text-muted-foreground">Off</span>
                          ) : (
                            "On"
                          )}
                          {res["auto-rebalance"] === undefined && (
                            <DefaultMark />
                          )}
                        </TableCell>
                      )}
                      <TableCell
                        className="max-w-[12rem] truncate text-xs text-muted-foreground"
                        title={res.comment ?? ""}
                      >
                        {res.comment || "—"}
                      </TableCell>
                      {canManage("ha") && (
                        <TableCell className="whitespace-nowrap text-right">
                          {canExecute(res.type === "ct" ? "container" : "vm") &&
                            (["migrate", "relocate"] as const).map((mode) => (
                              <Button
                                key={mode}
                                aria-label={`${mode === "migrate" ? "Migrate" : "Relocate"} resource ${res.sid}`}
                                title={
                                  mode === "migrate" ? "Migrate" : "Relocate"
                                }
                                variant="ghost"
                                size="sm"
                                className={ROW_ACTION}
                                onClick={() => {
                                  const live = serviceBySID.get(res.sid);
                                  setResMoving({
                                    mode,
                                    sid: res.sid,
                                    currentNode: live?.node,
                                    stopped:
                                      res.state === "stopped" ||
                                      res.state === "disabled",
                                  });
                                }}
                              >
                                {mode === "migrate" ? (
                                  <MoveRight className="h-4 w-4" />
                                ) : (
                                  <RefreshCw className="h-4 w-4" />
                                )}
                              </Button>
                            ))}
                          <Button
                            aria-label={`Edit resource ${res.sid}`}
                            variant="ghost"
                            size="sm"
                            className={ROW_ACTION}
                            onClick={() => {
                              setResEditing(res);
                            }}
                          >
                            <Pencil className="h-4 w-4" />
                          </Button>
                          <Button
                            aria-label={`Delete resource ${res.sid}`}
                            variant="ghost"
                            size="sm"
                            className={ROW_DELETE}
                            disabled={deleteResource.isPending}
                            onClick={() => {
                              setPurgeRules(true);
                              setPendingResource(res);
                            }}
                          >
                            <Trash2 className="h-4 w-4" />
                          </Button>
                        </TableCell>
                      )}
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            ) : (
              <p className="px-[18px] text-sm text-muted-foreground">
                No HA resources configured.
              </p>
            ))}
        </Panel>

        <HAMotionDialog
          clusterId={clusterId}
          target={resMoving}
          nodes={nodesQuery.data ?? []}
          onClose={() => {
            setResMoving(null);
          }}
        />

        {/* Edit-resource dialog */}
        <Dialog
          open={resEditing != null}
          onOpenChange={(open) => {
            if (!open) setResEditing(null);
          }}
        >
          <DialogContent className="max-w-md">
            <DialogHeader>
              <DialogTitle>Edit HA resource</DialogTitle>
            </DialogHeader>
            {resEditing && (
              <EditHAResourceForm
                clusterId={clusterId}
                pveVersion={pveVersion}
                sid={resEditing.sid}
                onSuccess={() => {
                  setResEditing(null);
                }}
              />
            )}
          </DialogContent>
        </Dialog>
      </TabsContent>

      <TabsContent
        value="groups"
        aria-label="Groups / Rules"
        aria-labelledby={undefined}
        className="mt-4 space-y-4"
      >
        {/* HA Rules section (PVE 9.0+) */}
        <Panel
          flush
          title="HA rules"
          aside={hasRules ? String((rulesQuery.data ?? []).length) : undefined}
          actions={
            canManage("ha") && rulesSupported ? (
              <Dialog open={ruleCreateOpen} onOpenChange={setRuleCreateOpen}>
                <DialogTrigger asChild>
                  <Button size="sm">
                    <Plus className="mr-2 h-4 w-4" />
                    Add rule
                  </Button>
                </DialogTrigger>
                <DialogContent className="max-w-lg">
                  <DialogHeader>
                    <DialogTitle>Create HA rule</DialogTitle>
                  </DialogHeader>
                  <HARuleForm
                    mode="create"
                    clusterId={clusterId}
                    pveVersion={pveVersion}
                    allVMs={allVMs}
                    allNodes={allNodes}
                    onSuccess={() => {
                      setRuleCreateOpen(false);
                    }}
                  />
                </DialogContent>
              </Dialog>
            ) : undefined
          }
        >
          {rulesQuery.isLoading && (
            <div className="px-[18px]">
              <Skeleton className="h-20 w-full" />
            </div>
          )}
          {rulesQuery.isError && (
            <div className="px-[18px]">
              <ErrorBanner error={rulesQuery.error} />
            </div>
          )}
          {!rulesQuery.isLoading &&
            !rulesQuery.isError &&
            (hasRules ? (
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>Rule</TableHead>
                    <TableHead>Type</TableHead>
                    <TableHead>Resources</TableHead>
                    <TableHead>Nodes / affinity</TableHead>
                    <TableHead>Strict</TableHead>
                    <TableHead>Comment</TableHead>
                    <TableHead>Enabled</TableHead>
                    <TableHead>{t("clusterHATab.ruleState")}</TableHead>
                    {canManage("ha") && (
                      <TableHead className="w-24">
                        <span className="sr-only">Actions</span>
                      </TableHead>
                    )}
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {(rulesQuery.data ?? []).map((r) => (
                    <TableRow key={r.rule}>
                      <TableCell className="font-medium">
                        {r.rule}
                        <ClusterHistoryButton
                          history={clusterHistories.haRule(clusterId, r.rule)}
                          title={r.rule}
                        />
                      </TableCell>
                      <TableCell>
                        <Badge variant="outline">{r.type}</Badge>
                      </TableCell>
                      <TableCell className="text-xs font-mono">
                        {r.resources}
                      </TableCell>
                      <TableCell className="text-xs font-mono">
                        {r.type === "resource-affinity"
                          ? (r.affinity ?? "—")
                          : r.affinity === "negative"
                            ? t("clusterHATab.avoidNodes", {
                                nodes: r.nodes ?? "",
                              })
                            : (r.nodes ?? "—")}
                      </TableCell>
                      <TableCell>
                        {r.type === "node-affinity" ? (
                          r.strict ? (
                            "Yes"
                          ) : (
                            <span className="text-muted-foreground">No</span>
                          )
                        ) : (
                          "—"
                        )}
                      </TableCell>
                      <TableCell
                        className="max-w-[10rem] truncate text-xs text-muted-foreground"
                        title={r.comment ?? ""}
                      >
                        {r.comment || "—"}
                      </TableCell>
                      <TableCell>
                        {canManage("ha") ? (
                          <Switch
                            aria-label={`Rule ${r.rule} enabled`}
                            checked={r.disable !== 1}
                            onCheckedChange={(checked) => {
                              handleQuickRuleDisable(r, !checked);
                            }}
                          />
                        ) : r.disable === 1 ? (
                          <Badge variant="secondary">Disabled</Badge>
                        ) : (
                          <Badge variant="healthy">Enabled</Badge>
                        )}
                      </TableCell>
                      <TableCell>
                        {/* Proxmox's State: a rule with feasibility errors
                            is dropped by the HA stack; the icon opens why. */}
                        {Object.keys(r.errors ?? {}).length > 0 ? (
                          <Button
                            variant="ghost"
                            size="sm"
                            className="h-7 w-7 p-0 text-amber-600 dark:text-amber-400"
                            aria-label={t("clusterHATab.ruleErrorsOf", {
                              rule: r.rule,
                            })}
                            title={t("clusterHATab.ruleHasErrors")}
                            onClick={() => {
                              setErrorsRule(r);
                            }}
                          >
                            <AlertTriangle className="h-4 w-4" />
                          </Button>
                        ) : (
                          <span
                            role="img"
                            aria-label={t("clusterHATab.ruleOK")}
                            title={t("clusterHATab.ruleOK")}
                          >
                            <Check className="h-4 w-4 text-muted-foreground" />
                          </span>
                        )}
                      </TableCell>
                      {canManage("ha") && (
                        <TableCell className="whitespace-nowrap text-right">
                          <Button
                            aria-label={`Edit rule ${r.rule}`}
                            variant="ghost"
                            size="sm"
                            className={ROW_ACTION}
                            onClick={() => {
                              setRuleEditing(r);
                            }}
                          >
                            <Pencil className="h-4 w-4" />
                          </Button>
                          <Button
                            aria-label={`Delete rule ${r.rule}`}
                            variant="ghost"
                            size="sm"
                            className={ROW_DELETE}
                            disabled={deleteRule.isPending}
                            onClick={() => {
                              setPendingRule(r);
                            }}
                          >
                            <Trash2 className="h-4 w-4" />
                          </Button>
                        </TableCell>
                      )}
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            ) : (
              <p className="px-[18px] text-sm text-muted-foreground">
                {rulesSupported
                  ? "No HA rules configured."
                  : versionKnown
                    ? "HA rules require Proxmox VE 9.0 or newer."
                    : "Checking the cluster's Proxmox VE version…"}
              </p>
            ))}
        </Panel>

        {/* Edit-rule dialog */}
        <Dialog
          open={ruleEditing != null}
          onOpenChange={(open) => {
            if (!open) setRuleEditing(null);
          }}
        >
          <DialogContent className="max-w-lg">
            <DialogHeader>
              <DialogTitle>Edit HA rule</DialogTitle>
            </DialogHeader>
            {ruleEditing && (
              <EditHARuleForm
                clusterId={clusterId}
                pveVersion={pveVersion}
                ruleId={ruleEditing.rule}
                allVMs={allVMs}
                allNodes={allNodes}
                onSuccess={() => {
                  setRuleEditing(null);
                }}
              />
            )}
          </DialogContent>
        </Dialog>
        <HARuleErrorsDialog
          rule={errorsRule}
          onClose={() => {
            setErrorsRule(null);
          }}
        />

        {/* HA Groups section. On PVE 9+ Proxmox auto-migrates groups to rules
            so this list is normally empty. We still surface it for PVE 8 and
            for any cluster where groups still exist — but not, with nothing
            to list, while the version is still unknown. */}
        {(hasGroups || (versionKnown && !rulesSupported)) && (
          <Panel
            flush
            title="HA groups"
            aside={
              rulesSupported
                ? "Legacy, superseded by rules in PVE 9"
                : undefined
            }
            actions={
              canManage("ha") && groupWritesAllowed ? (
                <Dialog
                  open={grpCreateOpen}
                  onOpenChange={(open) => {
                    // A new group starts empty: the nodes and comment are the
                    // edit dialog's too, and a closed create keeps what was typed.
                    if (open) {
                      setGrpError(null);
                      clearGroupForm();
                    }
                    setGrpCreateOpen(open);
                  }}
                >
                  <DialogTrigger asChild>
                    <Button size="sm">
                      <Plus className="mr-2 h-4 w-4" />
                      Add group
                    </Button>
                  </DialogTrigger>
                  <DialogContent className="max-w-sm">
                    <DialogHeader>
                      <DialogTitle>Create HA group</DialogTitle>
                    </DialogHeader>
                    <form onSubmit={handleCreateGroup} className="space-y-4">
                      <div className="space-y-2">
                        <Label>Group name</Label>
                        <Input
                          value={grpName}
                          onChange={(e) => {
                            setGrpName(e.target.value);
                          }}
                          required
                          placeholder="mygroup"
                        />
                      </div>
                      <div className="space-y-2">
                        <Label>Nodes and priorities</Label>
                        <NodePriorityGrid
                          nodes={allNodes}
                          value={grpNodes}
                          onChange={setGrpNodes}
                        />
                      </div>
                      <HAGroupSwitches
                        restricted={grpRestricted}
                        onRestricted={setGrpRestricted}
                        noFailback={grpNoFailback}
                        onNoFailback={setGrpNoFailback}
                      />
                      <div className="space-y-2">
                        <Label>Comment</Label>
                        <Textarea
                          value={grpComment}
                          rows={2}
                          onChange={(e) => {
                            setGrpComment(e.target.value);
                          }}
                        />
                      </div>
                      {grpError && (
                        <p role="alert" className="text-sm text-destructive">
                          {grpError}
                        </p>
                      )}
                      <Button
                        type="submit"
                        disabled={createGroup.isPending || grpNodes.size === 0}
                      >
                        {createGroup.isPending ? "Creating..." : "Create"}
                      </Button>
                    </form>
                  </DialogContent>
                </Dialog>
              ) : undefined
            }
          >
            {groupsDeprecated && (
              <p className="flex items-start gap-2 px-[18px] pb-3 text-[12.5px] text-amber-700 dark:text-amber-400">
                <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0" />
                <span>
                  Proxmox VE 9 migrated HA groups to <strong>HA rules</strong>{" "}
                  (node affinity).
                  {canManage("ha") && (
                    <>
                      {" "}
                      Creating or editing groups is disabled; use the{" "}
                      <strong>Rules</strong> section above.
                    </>
                  )}{" "}
                  Any existing groups are shown read-only.
                </span>
              </p>
            )}
            {groupsQuery.isLoading && (
              <div className="px-[18px]">
                <Skeleton className="h-20 w-full" />
              </div>
            )}
            {groupsQuery.isError && (
              <div className="px-[18px]">
                <ErrorBanner error={groupsQuery.error} />
              </div>
            )}
            {!groupsQuery.isLoading &&
              !groupsQuery.isError &&
              (hasGroups ? (
                <Table>
                  <TableHeader>
                    <TableRow>
                      <TableHead>Group</TableHead>
                      <TableHead>Nodes</TableHead>
                      <TableHead>Restricted</TableHead>
                      <TableHead>No failback</TableHead>
                      <TableHead>Comment</TableHead>
                      {canManage("ha") && (
                        <TableHead className="w-24">
                          <span className="sr-only">Actions</span>
                        </TableHead>
                      )}
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {(groupsQuery.data ?? []).map((g) => (
                      <TableRow key={g.group}>
                        <TableCell className="font-medium">
                          {g.group}
                          <ClusterHistoryButton
                            history={clusterHistories.haGroup(
                              clusterId,
                              g.group,
                            )}
                            title={g.group}
                          />
                        </TableCell>
                        <TableCell className="text-xs font-mono">
                          {g.nodes}
                        </TableCell>
                        <TableCell>
                          <YesNo value={Boolean(g.restricted)} />
                        </TableCell>
                        <TableCell>
                          <YesNo value={Boolean(g.nofailback)} />
                        </TableCell>
                        <TableCell
                          className="max-w-[10rem] truncate text-xs text-muted-foreground"
                          title={g.comment ?? ""}
                        >
                          {g.comment ?? "—"}
                        </TableCell>
                        {canManage("ha") && (
                          <TableCell className="whitespace-nowrap text-right">
                            {groupWritesAllowed && (
                              <Button
                                aria-label={`Edit group ${g.group}`}
                                variant="ghost"
                                size="sm"
                                className={ROW_ACTION}
                                onClick={() => {
                                  setGrpEditing(g);
                                }}
                              >
                                <Pencil className="h-4 w-4" />
                              </Button>
                            )}
                            <Button
                              aria-label={`Delete group ${g.group}`}
                              variant="ghost"
                              size="sm"
                              className={ROW_DELETE}
                              disabled={deleteGroup.isPending}
                              onClick={() => {
                                setPendingGroup(g);
                              }}
                            >
                              <Trash2 className="h-4 w-4" />
                            </Button>
                          </TableCell>
                        )}
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
              ) : (
                <p className="px-[18px] text-sm text-muted-foreground">
                  No HA groups configured.
                </p>
              ))}
          </Panel>
        )}

        {/* Edit-group dialog */}
        <Dialog
          open={grpEditing != null}
          onOpenChange={(open) => {
            if (!open) setGrpEditing(null);
          }}
        >
          <DialogContent className="max-w-sm">
            <DialogHeader>
              <DialogTitle>Edit HA group</DialogTitle>
            </DialogHeader>
            {grpEditing && (
              <EditHAGroupForm
                clusterId={clusterId}
                group={grpEditing.group}
                allNodes={allNodes}
                onDone={() => {
                  setGrpEditing(null);
                }}
              />
            )}
          </DialogContent>
        </Dialog>
      </TabsContent>

      <HistoryTabContent history={history} label="History" />

      {/*
        Resource delete (pve-ha-manager API2/HA/Resources.pm "delete", then
        HA/Config.pm delete_service_from_config) only drops the sid from
        resources.cfg. The CRM then forgets the service ("removing stale
        service", HA/Manager.pm) and the LRM acts only on services the CRM
        tracks (HA/LRM.pm manage_resources), so nothing stops or moves the
        guest. Where the API has `purge` (pve-ha-manager 5.0.7) it defaults
        to 1 and also takes the sid out of every rule, deleting a rule left
        empty; Proxmox's checkbox (window/ConfirmRemoveResource.js) sends 0
        when unticked. Older releases leave the rules alone.
      */}
      <ConfirmDeleteDialog
        target={pendingResource}
        onClose={() => {
          setPendingResource(null);
        }}
        onConfirm={(res) => {
          handleDeleteResource(res.sid, !purgeOffered || purgeRules);
        }}
        title={(res) => {
          const name = vmNameBySID.get(res.sid);
          return `Delete HA resource ${res.sid}${name ? ` (${name})` : ""}?`;
        }}
        description={(res) => (
          <>
            {`${res.sid} is no longer restarted after a failure or recovered to another node when its node fails; the guest itself is left as it is.`}
            {purgeOffered ? (
              <span className="mt-3 flex items-start gap-2">
                <Checkbox
                  id="ha-resource-purge"
                  className="mt-0.5"
                  checked={purgeRules}
                  onCheckedChange={(c) => {
                    setPurgeRules(c === true);
                  }}
                />
                <span>
                  <label
                    htmlFor="ha-resource-purge"
                    className="cursor-pointer text-foreground"
                  >
                    {t("clusterHATab.purge")}
                  </label>
                  <span className="block text-xs">
                    {t("clusterHATab.purgeHelp")}
                  </span>
                </span>
              </span>
            ) : (
              ` ${t("clusterHATab.purgeOlder")}`
            )}
          </>
        )}
      />
      {/*
        Rule delete (API2/HA/Rules.pm "delete_rule") only drops the rule
        from rules.cfg; the resources it names stay in resources.cfg.
      */}
      <ConfirmDeleteDialog
        target={pendingRule}
        onClose={() => {
          setPendingRule(null);
        }}
        onConfirm={(r) => {
          handleDeleteRule(r.rule);
        }}
        title={(r) => `Delete HA rule ${r.rule}?`}
        description={(r) =>
          r.disable === 1
            ? `Proxmox deletes this ${r.type} rule as soon as you confirm. It is disabled, so HA is not applying it to ${r.resources} now. Those resources stay HA-managed. To undo, create the rule again.`
            : `Proxmox deletes this ${r.type} rule as soon as you confirm, and HA stops applying it to ${r.resources}. Those resources stay HA-managed. To undo, create the rule again.`
        }
      />
      {/*
        Group delete (API2/HA/Groups.pm "delete") dies with "ha group is used
        by service" while any resource names the group, and with "ha groups
        have been migrated to rules" once PVE 9 migrated them.
      */}
      <ConfirmDeleteDialog
        target={pendingGroup}
        onClose={() => {
          setPendingGroup(null);
        }}
        onConfirm={(g) => {
          handleDeleteGroup(g.group);
        }}
        title={(g) => `Delete HA group ${g.group}?`}
        description={() =>
          "Proxmox deletes the group as soon as you confirm. It refuses while any HA resource is still assigned to the group, and on a cluster whose HA groups were migrated to rules. To undo, create the group again."
        }
      />
      {/*
        The LRM stops the guest with a shutdown (pve-ha-manager
        Resources/PVEVM.pm and PVECT.pm "shutdown"; only a VM's is forced once
        it times out, so the dialog promises no forced stop). The CRM still
        relocates a stopped resource on a node failure and not a disabled one
        (ha-manager(1), the resource "state" option).
      */}
      <ConfirmDeleteDialog
        target={pendingState}
        onClose={() => {
          setPendingState(null);
        }}
        onConfirm={(p) => {
          settle(
            freshResourceDigest(p.resource).then((digest) =>
              updateResource.mutateAsync({
                sid: p.sid,
                state: p.state,
                ...(digest !== undefined ? { digest } : {}),
              }),
            ),
            {
              action: t("clusterHATabActions.settingSidToState", {
                sid: p.sid,
                state: p.state,
              }),
              onError: handleResourceWriteError,
            },
          );
        }}
        title={(p) => {
          const name = vmNameBySID.get(p.sid);
          return `Set ${p.sid}${name ? ` (${name})` : ""} to ${p.state}?`;
        }}
        description={(p) =>
          `HA shuts ${p.sid} down shortly after you confirm, if it is running, and keeps it stopped until it is started again. ${
            p.state === "stopped"
              ? "If its node fails, HA still moves it to another node, stopped."
              : "Unlike stopped, it is not moved to another node if its node fails."
          }`
        }
        confirmLabel={(p) => `Set to ${p.state}`}
      />
    </Tabs>
  );
}

// --- Group editor (PVE 8) ---

/**
 * The PVE 8 group editor: the groups list read again as it opens (staleTime
 * 0) and pinned (usePinnedRead), so its save sends that read's digest, never
 * the cached list's. A save refused as stale (409) offers Reload.
 */
function EditHAGroupForm({
  clusterId,
  group,
  allNodes,
  onDone,
}: {
  clusterId: string;
  group: string;
  allNodes: NodeResponse[];
  onDone: () => void;
}) {
  const { t } = useTranslation("clusters");
  const query = useHAGroups(clusterId, { fresh: true });
  const { opened, generation, reload } = usePinnedRead(query);
  if (opened === null) {
    return query.isError && !query.isFetching ? (
      <p className="text-sm text-destructive">
        {t("clusterHATab.groupReadFailed")}
      </p>
    ) : (
      <Skeleton className="h-32 w-full" />
    );
  }
  const read = opened.find((g) => g.group === group);
  if (read === undefined) {
    return (
      <p className="text-sm text-muted-foreground">
        {t("clusterHATab.groupGone")}
      </p>
    );
  }
  return (
    <HAGroupEditFields
      key={generation}
      clusterId={clusterId}
      group={read}
      allNodes={allNodes}
      onDone={onDone}
      onReload={() => {
        void reload();
      }}
    />
  );
}

function HAGroupEditFields({
  clusterId,
  group,
  allNodes,
  onDone,
  onReload,
}: {
  clusterId: string;
  group: HAGroup;
  allNodes: NodeResponse[];
  onDone: () => void;
  onReload: () => void;
}) {
  const { t } = useTranslation("clusters");
  const updateGroup = useUpdateHAGroup(clusterId);
  // The form shows a failure itself; one that lands after it closed is toasted.
  const settle = useSaveOutcome();
  const [nodes, setNodes] = useState(() => parseNodePriorities(group.nodes));
  const [restricted, setRestricted] = useState(group.restricted === 1);
  const [noFailback, setNoFailback] = useState(group.nofailback === 1);
  const [comment, setComment] = useState(group.comment ?? "");
  const [error, setError] = useState<string | null>(null);
  const [stale, setStale] = useState(false);

  const handleSubmit = (e: React.SyntheticEvent) => {
    e.preventDefault();
    setError(null);
    settle(
      updateGroup.mutateAsync({
        group: group.group,
        nodes: serializeNodePriorities(nodes),
        restricted: restricted ? 1 : 0,
        nofailback: noFailback ? 1 : 0,
        comment,
        ...(group.digest !== undefined ? { digest: group.digest } : {}),
      }),
      {
        action: t("clusterHATabActions.savingHAGroupGroup", {
          group: group.group,
        }),
        onSuccess: onDone,
        onError: (err) => {
          setError(describeError(err) || "Operation failed");
          setStale(err instanceof ApiClientError && err.status === 409);
        },
      },
    );
  };

  return (
    <form onSubmit={handleSubmit} className="space-y-4">
      <div className="space-y-2">
        <Label>Group</Label>
        <Input value={group.group} disabled />
      </div>
      <div className="space-y-2">
        <Label>Nodes and priorities</Label>
        <NodePriorityGrid nodes={allNodes} value={nodes} onChange={setNodes} />
      </div>
      <HAGroupSwitches
        restricted={restricted}
        onRestricted={setRestricted}
        noFailback={noFailback}
        onNoFailback={setNoFailback}
      />
      <div className="space-y-2">
        <Label>Comment</Label>
        <Textarea
          value={comment}
          rows={2}
          onChange={(e) => {
            setComment(e.target.value);
          }}
        />
      </div>
      {error && (
        <div role="alert" className="space-y-2 text-sm text-destructive">
          <p>{error}</p>
          {stale && (
            <Button
              type="button"
              variant="outline"
              size="sm"
              onClick={onReload}
            >
              {t("clusterHATab.reload")}
            </Button>
          )}
        </div>
      )}
      <Button
        type="submit"
        disabled={updateGroup.isPending || stale || nodes.size === 0}
      >
        {updateGroup.isPending ? "Saving..." : "Save"}
      </Button>
    </form>
  );
}

/** A PVE 8 group's Restricted and No failback (pve-ha-manager Groups.pm). */
function HAGroupSwitches({
  restricted,
  onRestricted,
  noFailback,
  onNoFailback,
}: {
  restricted: boolean;
  onRestricted: (on: boolean) => void;
  noFailback: boolean;
  onNoFailback: (on: boolean) => void;
}) {
  const { t } = useTranslation("clusters");
  return (
    <>
      <div className="flex items-center justify-between gap-3 rounded-md border p-3">
        <div>
          <Label htmlFor="ha-group-restricted" className="cursor-pointer">
            {t("clusterHATab.restricted")}
          </Label>
          <p className="text-xs text-muted-foreground">
            {t("clusterHATab.restrictedHelp")}
          </p>
        </div>
        <Switch
          id="ha-group-restricted"
          checked={restricted}
          onCheckedChange={onRestricted}
        />
      </div>
      <div className="flex items-center justify-between gap-3 rounded-md border p-3">
        <div>
          <Label htmlFor="ha-group-nofailback" className="cursor-pointer">
            {t("clusterHATab.noFailback")}
          </Label>
          <p className="text-xs text-muted-foreground">
            {t("clusterHATab.noFailbackHelp")}
          </p>
        </div>
        <Switch
          id="ha-group-nofailback"
          checked={noFailback}
          onCheckedChange={onNoFailback}
        />
      </div>
    </>
  );
}

// --- Resource settings ---

/**
 * A resource's live state, from its status/current service row: Proxmox's
 * verbose state, with the CRM's own state beside it, muted, when the two
 * differ (a "starting" the CRM still calls "stopped"). No row, as before the
 * status loads or for a resource the CRM has not seen, is a dash.
 */
function LiveState({ service }: { service: HAStatusEntry | undefined }) {
  if (!service?.state) return <>—</>;
  const crm = service.crm_state;
  return (
    <>
      {statusBadge(service.state)}
      {crm !== undefined && crm !== "" && crm !== service.state && (
        <span
          className="ml-1.5 text-xs text-muted-foreground"
          title="CRM state"
        >
          {crm}
        </span>
      )}
    </>
  );
}

/**
 * Marks a value as Proxmox's default rather than one the resource sets, so a
 * resource on the defaults reads differently from one pinned to the same
 * value.
 */
function DefaultMark() {
  return (
    <span
      className="text-muted-foreground"
      title="Not set on this resource, so Proxmox's default applies"
    >
      {" (default)"}
    </span>
  );
}

/**
 * A count an HA resource may leave unset (see HA_RESOURCE_DEFAULTS). Proxmox
 * returns the raw config, so an unset one arrives absent, not as 0: shown as
 * Proxmox's default, marked as a default, while an explicit value — 0 included
 * — shows as itself.
 */
function ResourceSetting({
  value,
  fallback,
}: {
  value: number | undefined;
  fallback: number;
}) {
  if (value !== undefined) return <>{value}</>;
  return (
    <>
      {fallback}
      <DefaultMark />
    </>
  );
}

// --- Status strip ---

/** "2 maintenance requested", or "" for none. */
function countOf(count: number, what: string): string {
  return count > 0 ? `${String(count)} ${what}` : "";
}

/**
 * What the master entry says after "<node> (<state>, <time>)": a disarm and the
 * CRS mode with its load imbalance (pve-ha-manager Status.pm), "" for none.
 */
function masterExtra(status: string): string {
  const match = /^\S+ \([^)]*\)(.*)$/.exec(status);
  return (match?.[1] ?? "").replace(/^\s*-\s*/, "").trim();
}

/** A yes or no in a table: said in words, the no kept quiet. */
function YesNo({ value }: { value: boolean }) {
  return value ? <>Yes</> : <span className="text-muted-foreground">No</span>;
}

/**
 * The HA stack at a glance: who the manager is, whether the cluster has
 * quorum, and how many nodes and services HA is tracking.
 */
function HAStatusStrip({
  manager,
  quorum,
  nodes,
  services,
}: {
  manager: HAStatusEntry | undefined;
  quorum: HAStatusEntry | undefined;
  nodes: HAStatusEntry[];
  services: HAStatusEntry[];
}) {
  const managerActive =
    manager != null &&
    (manager.status.includes("active") || manager.state === "active");
  const hasQuorum =
    quorum != null && (quorum.quorate ?? quorum.status === "OK");
  const nodesActive = nodes.filter((n) => n.status.includes("active")).length;
  const nodesSub = [
    `${String(nodesActive)} active`,
    countOf(
      nodes.filter((n) => n["maintenance-requested"] === true).length,
      "maintenance requested",
    ),
    countOf(
      nodes.filter((n) => n["maintenance-request-queued"] === true).length,
      "pending",
    ),
  ]
    .filter((part) => part !== "")
    .join(" · ");
  const servicesActive = services.filter(
    (s) => s.state === "started" || s.status === "active",
  ).length;
  return (
    <StatStrip>
      <Stat
        label="HA manager"
        value={
          manager == null
            ? "Not available"
            : managerActive
              ? "Active"
              : "Not active"
        }
        tone={manager == null ? "quiet" : managerActive ? "default" : "bad"}
        sub={
          manager == null
            ? undefined
            : managerActive
              ? [
                  manager.node ? `Master node: ${manager.node}` : "",
                  masterExtra(manager.status),
                ]
                  .filter((part) => part !== "")
                  .join(" · ") || undefined
              : manager.status
        }
      />
      <Stat
        label="Quorum"
        value={quorum == null ? "Unknown" : hasQuorum ? "OK" : "No quorum"}
        tone={quorum == null ? "quiet" : hasQuorum ? "default" : "bad"}
        sub={quorum == null ? "No quorum data" : undefined}
      />
      <Stat
        label="Nodes"
        value={String(nodes.length)}
        tone={nodes.length === 0 ? "quiet" : "default"}
        sub={nodes.length > 0 ? nodesSub : undefined}
      />
      <Stat
        label="HA services"
        value={String(services.length)}
        tone={services.length === 0 ? "quiet" : "default"}
        sub={
          services.length > 0 ? `${String(servicesActive)} active` : undefined
        }
      />
    </StatStrip>
  );
}
