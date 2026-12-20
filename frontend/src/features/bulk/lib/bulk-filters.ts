import type { VMResponse } from "@/types/api";
import { splitTags } from "@/lib/tags";

/** The four node calls, in the spelling of Proxmox's paths. */
export type BulkAction = "startall" | "stopall" | "suspendall" | "migrateall";

/**
 * The text key of an action. The datacenter's suspend only pauses VMs in RAM
 * (Proxmox's window sends no to-disk); the node's hibernates them.
 */
export function actionKey(action: BulkAction, node: string | null): string {
  return node === null && action === "suspendall" ? "suspendallRam" : action;
}

/** The most guests the API takes in vms (registry_bulk.go bulkCommonParams). */
export const BULK_MAX_GUESTS = 1000;

/** The datacenter's spelling of each (/cluster/bulk-action/guest/…). */
export const CLUSTER_PATH: Record<BulkAction, string> = {
  startall: "start",
  stopall: "shutdown",
  suspendall: "suspend",
  migrateall: "migrate",
};

/** The filters of Proxmox's Bulk Action window (window/BulkAction.js). */
export interface BulkFilters {
  /** Case-insensitive part of the name. */
  name: string;
  /** "" for all, else a status the guest's own contains (Proxmox compares by substring). */
  status: string;
  pools: string[];
  /** "" for all, "qemu" or "lxc". */
  type: string;
  /** A guest with at least one of these; none given matches all. */
  includeTags: string[];
  /** A guest with none of these. */
  excludeTags: string[];
  haStates: string[];
}

/**
 * The window's starting filters: start offers the stopped guests, shutdown and
 * suspend the running ones, suspend only VMs; migrate everything.
 */
export function defaultFilters(action: BulkAction): BulkFilters {
  const status: Record<BulkAction, string> = {
    startall: "stopped",
    stopall: "running",
    suspendall: "running",
    migrateall: "",
  };
  return {
    name: "",
    status: status[action],
    pools: [],
    type: action === "suspendall" ? "qemu" : "",
    includeTags: [],
    excludeTags: [],
    haStates: [],
  };
}

/** How many filters are set, as the window's "Filters (n)" counts them. */
export function activeFilterCount(f: BulkFilters): number {
  return [
    f.name !== "",
    f.status !== "",
    f.pools.length > 0,
    f.type !== "",
    f.includeTags.length > 0,
    f.excludeTags.length > 0,
    f.haStates.length > 0,
  ].filter(Boolean).length;
}

/**
 * The guests the filters let through. Templates are offered for migrate only,
 * as Proxmox's window does: a template cannot be started, stopped or suspended.
 */
export function filterGuests(
  guests: readonly VMResponse[],
  f: BulkFilters,
  action: BulkAction,
): VMResponse[] {
  const name = f.name.toLowerCase();
  return guests.filter((g) => {
    if (g.template && action !== "migrateall") return false;
    const tags = splitTags(g.tags);
    return (
      g.name.toLowerCase().includes(name) &&
      (f.pools.length === 0 || f.pools.includes(g.pool)) &&
      (f.haStates.length === 0 || f.haStates.includes(g.ha_state)) &&
      (f.status === "" || g.status.includes(f.status)) &&
      (f.type === "" || g.type.includes(f.type)) &&
      (f.includeTags.length === 0 ||
        tags.some((tag) => f.includeTags.includes(tag))) &&
      tags.every((tag) => !f.excludeTags.includes(tag))
    );
  });
}
