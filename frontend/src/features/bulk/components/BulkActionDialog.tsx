import { useMemo, useState } from "react";
import { useTranslation } from "react-i18next";

import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  useClusterNodes,
  useClusterVMs,
} from "@/features/clusters/api/cluster-queries";
import { useAuth } from "@/hooks/useAuth";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { describeError } from "@/lib/api-error";
import {
  PVE_NODE_FEATURES,
  isNodePVEAtLeast,
  offersOnNode,
} from "@/lib/pve-version";
import { splitTags } from "@/lib/tags";
import { useTaskLogStore } from "@/stores/task-log-store";
import { useBulkAction, type BulkBody } from "../api/bulk-queries";
import {
  activeFilterCount,
  BULK_MAX_GUESTS,
  defaultFilters,
  filterGuests,
  actionKey,
  type BulkAction,
  type BulkFilters,
} from "../lib/bulk-filters";
import { MultiFilter } from "./MultiFilter";

const SELECT_CLASS =
  "flex h-9 w-full rounded-md border border-input bg-background px-3 py-1 text-sm shadow-xs transition-colors focus-visible:outline-hidden focus-visible:ring-1 focus-visible:ring-ring";

/**
 * Proxmox's Bulk Action window for one node, or (no node) the datacenter:
 * options of the action, filters over its guests (all that match start out
 * selected), and one button that sends the selection as a single task, which
 * then opens in the task log.
 */
export function BulkActionDialog({
  clusterId,
  clusterPveVersion,
  node,
  nodePveVersion,
  otherNodes,
  action,
  onClose,
}: {
  clusterId: string;
  clusterPveVersion: string;
  /** The node, or null for every guest of the cluster. */
  node: string | null;
  nodePveVersion: string;
  /** The other online nodes (all of them, for the cluster): where a migration can go. */
  otherNodes: readonly string[];
  action: BulkAction;
  onClose: () => void;
}) {
  const { t } = useTranslation("clusters");
  const { canExecute } = useAuth();
  const nodes = useClusterNodes(clusterId);
  const vms = useClusterVMs(clusterId);
  const mutation = useBulkAction(clusterId, node, action);
  const settle = useSaveOutcome(`${clusterId}/${node ?? "cluster"}/${action}`);
  const setPanelOpen = useTaskLogStore((s) => s.setPanelOpen);
  const setFocusedTask = useTaskLogStore((s) => s.setFocusedTask);

  // Only the guests the caller may power, of this node (every node for the cluster).
  const nodeId = nodes.data?.find((n) => n.name === node)?.id;
  const guests = useMemo(
    () =>
      (vms.data ?? []).filter(
        (g) =>
          (node === null || g.node_id === nodeId) &&
          canExecute(g.type === "lxc" ? "container" : "vm"),
      ),
    [vms.data, node, nodeId, canExecute],
  );

  const [filters, setFilters] = useState<BulkFilters>(() =>
    defaultFilters(action),
  );
  // Ids taken out of the selection by hand; a filter change selects all again.
  const [excluded, setExcluded] = useState<ReadonlySet<number>>(new Set());
  const matching = useMemo(
    () => filterGuests(guests, filters, action),
    [guests, filters, action],
  );
  const selected = matching.filter((g) => !excluded.has(g.vmid));

  const [force, setForce] = useState(true);
  const [timeout, setTimeoutValue] = useState("");
  // A node's migrate needs a count (Proxmox has none of its own before the
  // datacenter's); the datacenter's falls back to 1 on every release.
  const nodeMigrate = action === "migrateall" && node !== null;
  const [workers, setWorkers] = useState(nodeMigrate ? "1" : "");
  const [target, setTarget] = useState("");
  const [localDisks, setLocalDisks] = useState(true);
  const [error, setError] = useState<string | null>(null);

  // Proxmox's migrate has its own count (maxworkers) on every release; the
  // others take one from 9.1.2, and the server sends it only to a node whose
  // version is known to have it. The datacenter's calls all take one: the
  // server spells it for the oldest node.
  const hasWorkers =
    node === null ||
    action === "migrateall" ||
    (isNodePVEAtLeast(nodePveVersion, PVE_NODE_FEATURES.BULK_MAX_WORKERS) &&
      offersOnNode(
        clusterPveVersion,
        nodePveVersion,
        PVE_NODE_FEATURES.BULK_MAX_WORKERS,
      ));

  const update = (next: Partial<BulkFilters>) => {
    setFilters((f) => ({ ...f, ...next }));
    setExcluded(new Set());
  };
  const pools = [...new Set(guests.map((g) => g.pool).filter((x) => x !== ""))];
  const haStates = [
    ...new Set(guests.map((g) => g.ha_state).filter((x) => x !== "")),
  ];
  const tags = [...new Set(guests.flatMap((g) => splitTags(g.tags)))];
  // The window's own default must be on offer, or its select reads "All".
  const statuses = [
    ...new Set(
      [...guests.map((g) => g.status), filters.status].filter((x) => x !== ""),
    ),
  ];
  const runningCT =
    action === "migrateall" &&
    selected.some((g) => g.type === "lxc" && g.status === "running");
  // Proxmox's bulk start only starts: a suspended container boots afresh and
  // loses its checkpoint, which only its own Resume restores.
  const suspendedCT =
    action === "startall" &&
    selected.some((g) => g.type === "lxc" && g.status === "suspended");

  const tooMany = selected.length > BULK_MAX_GUESTS;
  const workersValue = Number.parseInt(workers, 10);
  const timeoutValue = Number.parseInt(timeout, 10);
  const workersOK =
    workers === "" ? !nodeMigrate : workersValue >= 1 && workersValue <= 64;
  const timeoutOK =
    timeout === "" || (timeoutValue >= 0 && timeoutValue <= 7200);
  const ready =
    selected.length > 0 &&
    !tooMany &&
    workersOK &&
    timeoutOK &&
    (action !== "migrateall" || target !== "") &&
    !mutation.isPending;

  const send = () => {
    const body: BulkBody = { vms: selected.map((g) => g.vmid) };
    if (hasWorkers && workers !== "") body.max_workers = workersValue;
    // Only a node's start has Force; the datacenter's migrate is always online.
    if (action === "startall" && node !== null) body.force = true;
    if (action === "stopall") {
      body.force_stop = force;
      if (timeout !== "") body.timeout = timeoutValue;
    }
    if (action === "migrateall") {
      body.target = target;
      body.with_local_disks = localDisks;
      if (node === null) body.online = true;
    }
    setError(null);
    const description =
      node === null
        ? t("bulkActions.startedCluster", {
            action: t(`bulkActions.${actionKey(action, node)}`),
          })
        : t("bulkActions.started", {
            action: t(`bulkActions.${actionKey(action, node)}`),
            node,
          });
    const open = (data: { upid: string }) => {
      setFocusedTask({ clusterId, upid: data.upid, description });
      setPanelOpen(true);
    };
    settle(mutation.mutateAsync(body), {
      action: description,
      onSuccess: (data) => {
        open(data);
        onClose();
      },
      onLateSuccess: open,
      onError: (err) => {
        setError(describeError(err) || "Unknown error");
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
      <DialogContent className="max-w-3xl">
        <DialogHeader>
          <DialogTitle>
            {t(`bulkActions.${actionKey(action, node)}`)} —{" "}
            {node ?? t("bulkActions.cluster")}
          </DialogTitle>
        </DialogHeader>

        <div className="grid gap-3 sm:grid-cols-2">
          {action === "migrateall" && (
            <div className="space-y-1">
              <Label htmlFor="bulk-target">{t("bulkActions.target")}</Label>
              <select
                id="bulk-target"
                className={SELECT_CLASS}
                value={target}
                onChange={(e) => {
                  setTarget(e.target.value);
                }}
              >
                <option value="">{t("bulkActions.targetPlaceholder")}</option>
                {otherNodes.map((n) => (
                  <option key={n} value={n}>
                    {n}
                  </option>
                ))}
              </select>
            </div>
          )}
          {action === "stopall" && (
            <>
              <div className="flex items-center gap-2">
                <Checkbox
                  id="bulk-force"
                  checked={force}
                  onCheckedChange={(v) => {
                    setForce(v === true);
                  }}
                />
                <Label htmlFor="bulk-force">{t("bulkActions.forceStop")}</Label>
              </div>
              <div className="space-y-1">
                <Label htmlFor="bulk-timeout">{t("bulkActions.timeout")}</Label>
                <Input
                  id="bulk-timeout"
                  inputMode="numeric"
                  placeholder={t("bulkActions.timeoutAuto")}
                  value={timeout}
                  aria-invalid={!timeoutOK}
                  onChange={(e) => {
                    setTimeoutValue(e.target.value);
                  }}
                />
              </div>
            </>
          )}
          {hasWorkers && (
            <div className="space-y-1">
              <Label htmlFor="bulk-workers">{t("bulkActions.parallel")}</Label>
              <Input
                id="bulk-workers"
                inputMode="numeric"
                placeholder={t("bulkActions.parallelAuto")}
                value={workers}
                aria-invalid={!workersOK}
                onChange={(e) => {
                  setWorkers(e.target.value);
                }}
              />
            </div>
          )}
          {action === "migrateall" && (
            <div className="flex items-center gap-2">
              <Checkbox
                id="bulk-local-disks"
                checked={localDisks}
                onCheckedChange={(v) => {
                  setLocalDisks(v === true);
                }}
              />
              <Label htmlFor="bulk-local-disks">
                {t("bulkActions.localDisks")}
              </Label>
            </div>
          )}
        </div>
        {runningCT && (
          <p className="text-sm text-muted-foreground">
            {t("bulkActions.restartWarning")}
          </p>
        )}
        {suspendedCT && (
          <p className="text-sm text-muted-foreground">
            {t("bulkActions.suspendedWarning")}
          </p>
        )}
        {action === "migrateall" && (
          <p className="text-sm text-muted-foreground">
            {t("bulkActions.migrateWarning")}
          </p>
        )}

        <fieldset className="space-y-2 rounded-md border p-3">
          <legend className="px-1 text-sm font-medium">
            {activeFilterCount(filters) > 0
              ? t("bulkActions.filtersCount", {
                  count: activeFilterCount(filters),
                })
              : t("bulkActions.filters")}
          </legend>
          <div className="grid gap-3 sm:grid-cols-3">
            <div className="space-y-1">
              <Label htmlFor="bulk-name">{t("bulkActions.filterName")}</Label>
              <Input
                id="bulk-name"
                value={filters.name}
                onChange={(e) => {
                  update({ name: e.target.value });
                }}
              />
            </div>
            <div className="space-y-1">
              <Label htmlFor="bulk-status">
                {t("bulkActions.filterStatus")}
              </Label>
              <select
                id="bulk-status"
                className={SELECT_CLASS}
                value={filters.status}
                onChange={(e) => {
                  update({ status: e.target.value });
                }}
              >
                <option value="">{t("bulkActions.all")}</option>
                {statuses.map((s) => (
                  <option key={s} value={s}>
                    {s}
                  </option>
                ))}
              </select>
            </div>
            <div className="space-y-1">
              <Label htmlFor="bulk-type">{t("bulkActions.filterType")}</Label>
              <select
                id="bulk-type"
                className={SELECT_CLASS}
                value={filters.type}
                onChange={(e) => {
                  update({ type: e.target.value });
                }}
              >
                <option value="">{t("bulkActions.all")}</option>
                <option value="qemu">{t("bulkActions.typeVM")}</option>
                <option value="lxc">{t("bulkActions.typeCT")}</option>
              </select>
            </div>
            <div className="space-y-1">
              <Label>{t("bulkActions.filterPool")}</Label>
              <MultiFilter
                label={t("bulkActions.filterPool")}
                options={pools}
                value={filters.pools}
                onChange={(pools) => {
                  update({ pools });
                }}
              />
            </div>
            <div className="space-y-1">
              <Label>{t("bulkActions.filterIncludeTags")}</Label>
              <MultiFilter
                label={t("bulkActions.filterIncludeTags")}
                options={tags}
                value={filters.includeTags}
                onChange={(includeTags) => {
                  update({ includeTags });
                }}
              />
            </div>
            <div className="space-y-1">
              <Label>{t("bulkActions.filterExcludeTags")}</Label>
              <MultiFilter
                label={t("bulkActions.filterExcludeTags")}
                options={tags}
                value={filters.excludeTags}
                onChange={(excludeTags) => {
                  update({ excludeTags });
                }}
              />
            </div>
            <div className="space-y-1">
              <Label>{t("bulkActions.filterHA")}</Label>
              <MultiFilter
                label={t("bulkActions.filterHA")}
                options={haStates}
                value={filters.haStates}
                onChange={(haStates) => {
                  update({ haStates });
                }}
              />
            </div>
            <div className="flex items-end">
              <Button
                variant="outline"
                size="sm"
                disabled={activeFilterCount(filters) === 0}
                onClick={() => {
                  update({
                    ...defaultFilters(action),
                    status: "",
                    type: "",
                  });
                }}
              >
                {t("bulkActions.clearFilters")}
              </Button>
            </div>
          </div>
        </fieldset>

        <div className="space-y-1">
          <p className="text-xs text-muted-foreground">
            {t("bulkActions.selected", {
              selected: selected.length,
              total: matching.length,
            })}
          </p>
          {tooMany && (
            <p className="text-xs text-destructive">
              {t("bulkActions.tooMany", { max: BULK_MAX_GUESTS })}
            </p>
          )}
          <div className="max-h-56 space-y-0.5 overflow-auto rounded-md border p-1">
            {matching.length === 0 && (
              <p className="p-2 text-sm text-muted-foreground">
                {t("bulkActions.noGuests")}
              </p>
            )}
            {matching.map((g) => (
              <label
                key={g.vmid}
                className="flex items-center gap-2 rounded px-2 py-1 text-sm hover:bg-muted"
              >
                <Checkbox
                  checked={!excluded.has(g.vmid)}
                  onCheckedChange={(v) => {
                    setExcluded((prev) => {
                      const next = new Set(prev);
                      if (v === true) next.delete(g.vmid);
                      else next.add(g.vmid);
                      return next;
                    });
                  }}
                />
                <span className="w-14 tabular-nums">{g.vmid}</span>
                <span className="min-w-0 flex-1 truncate">{g.name}</span>
                <span className="text-xs text-muted-foreground">
                  {g.type === "lxc"
                    ? t("bulkActions.typeCT")
                    : t("bulkActions.typeVM")}{" "}
                  · {g.status}
                </span>
              </label>
            ))}
          </div>
        </div>

        {error && (
          <p role="alert" className="text-sm text-destructive">
            {error}
          </p>
        )}
        <div className="flex justify-end gap-2 pt-1">
          <Button variant="outline" onClick={onClose}>
            Cancel
          </Button>
          <Button onClick={send} disabled={!ready}>
            {t(`bulkActions.${actionKey(action, node)}Button`, {
              count: selected.length,
            })}
          </Button>
        </div>
      </DialogContent>
    </Dialog>
  );
}
