import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { useClusterNodes } from "@/features/clusters/api/cluster-queries";
import { useTasks } from "@/features/tasks/api/tasks-queries";
import {
  isNodePVEAtLeast,
  isPVEVersionKnown,
  nodePVEVersion,
  PVE_NODE_FEATURES,
} from "@/lib/pve-version";
import { useVM } from "../api/vm-queries";
import type { ResourceKind, VMActionOptions } from "../types/vm";

/** The shutdown task Stop overrules, per guest kind (PVE GuestStop.js). */
const SHUTDOWN_TASK: Record<ResourceKind, string> = {
  vm: "qmshutdown",
  ct: "vzshutdown",
};

export interface StopOverruleState {
  /** The node is known to have overrule-shutdown, or its version is not known. */
  offered: boolean;
  /** Proxmox refuses it for an HA-managed guest. */
  disabled: boolean;
  /** Ticked by default: a shutdown of the guest is running. */
  ticked: boolean;
}

/**
 * Proxmox's "Overrule active shutdown tasks" box (GuestStop.js): ticked when a
 * shutdown of the guest runs, off for a guest in HA, which qemu-server refuses
 * ("Not applicable for HA resources"). An ignored HA resource is not managed.
 */
export function stopOverruleState(
  nodePveVersion: string,
  haState: string,
  shutdownRunning: boolean,
): StopOverruleState {
  const offered =
    !isPVEVersionKnown(nodePVEVersion(nodePveVersion)) ||
    isNodePVEAtLeast(nodePveVersion, PVE_NODE_FEATURES.STOP_OVERRULE_SHUTDOWN);
  const ha = haState.trim().toLowerCase();
  const disabled = ha !== "" && ha !== "ignored";
  return { offered, disabled, ticked: shutdownRunning && !disabled };
}

/**
 * The overrule box of a guest's Stop confirmation, while `open`. VMs only for
 * now: the container route does not take the parameter yet.
 * `ownShutdownRunning` is a shutdown the caller itself started and still runs.
 */
export function useStopOverrule(
  clusterId: string,
  resourceId: string,
  kind: ResourceKind,
  open: boolean,
  ownShutdownRunning = false,
) {
  const { t } = useTranslation("vms");
  const takes = kind === "vm";
  // Read only while the confirmation is open; the guest page has them cached.
  const asks = takes && open;
  const { data: guest } = useVM(clusterId, asks ? resourceId : "", kind);
  const { data: nodes } = useClusterNodes(asks ? clusterId : "");
  const { data: running } = useTasks({
    limit: 50,
    offset: 0,
    clusterId,
    status: "running",
    sort: "started",
    order: "desc",
    vmids: guest ? [guest.vmid] : undefined,
    enabled: asks && guest !== undefined,
  });
  const shutdownRunning =
    ownShutdownRunning ||
    (running?.items.some((task) => task.task_type === SHUTDOWN_TASK[kind]) ??
      false);
  const state = stopOverruleState(
    nodes?.find((n) => n.id === guest?.node_id)?.pve_version ?? "",
    guest?.ha_state ?? "",
    shutdownRunning,
  );

  // The user's own choice, until the confirmation closes.
  const [choice, setChoice] = useState<boolean | null>(null);
  useEffect(() => {
    if (!open) setChoice(null);
  }, [open]);

  const shown = takes && state.offered;
  const checked = !state.disabled && (choice ?? state.ticked);
  const options: VMActionOptions =
    shown && checked ? { overrule_shutdown: true } : {};
  return {
    shown,
    options,
    field: {
      id: "stop-overrule-shutdown",
      label: t("stopOverrule.label"),
      hint: state.disabled ? t("stopOverrule.haManaged") : undefined,
      checked,
      disabled: state.disabled,
      onCheckedChange: setChoice,
    },
  };
}
