import type { ListSearchSchema } from "@/lib/list-search/types";
import {
  STATUS_ORDER,
  statusValues,
  TYPE_SYNONYMS,
} from "@/features/inventory/lib/inventory-search";
import type { BackupCoverageEntry, BackupProviderId } from "../types/backup";

export const PROVIDER_NAMES: Record<BackupProviderId, string> = {
  pbs: "PBS",
  pve: "Proxmox VE",
  veeam: "Veeam",
};

/** How fresh a guest's newest backup is, as the Coverage column says it. */
export const COVERAGE_LABEL: Record<
  BackupCoverageEntry["coverage_status"],
  string
> = {
  recent: "Protected",
  stale: "Stale",
  none: "No backup",
  not_eligible: "Not a target",
};

/**
 * The freshest backup from ANY provider. Reading only latest_backup showed
 * "Never" beside a "Protected" badge for every guest Veeam or Proxmox VE
 * protects, since that field is deliberately still the PBS figure.
 */
export function freshestBackup(entry: BackupCoverageEntry): number | null {
  const points = [
    entry.latest_backup,
    entry.pve?.latest_archive ?? null,
    entry.veeam?.latest_restore_point
      ? Math.floor(new Date(entry.veeam.latest_restore_point).getTime() / 1000)
      : null,
  ].filter((p): p is number => p != null);
  return points.length > 0 ? Math.max(...points) : null;
}

/** The coverage table's search. */
export const coverageSearch: ListSearchSchema<BackupCoverageEntry> = {
  fields: [
    {
      kind: "enum",
      key: "coverage",
      label: "Coverage",
      values: (e) => [COVERAGE_LABEL[e.coverage_status]],
      order: Object.values(COVERAGE_LABEL),
    },
    {
      kind: "enum",
      key: "status",
      label: "Status",
      words: ["state"],
      values: (e) => statusValues(e.status, e.run_state),
      order: STATUS_ORDER,
    },
    {
      kind: "enum",
      key: "cluster",
      label: "Cluster",
      values: (e) => [e.cluster_name],
    },
    {
      kind: "enum",
      key: "type",
      label: "Type",
      values: (e) => [e.type === "qemu" ? "VM" : "CT"],
      synonyms: TYPE_SYNONYMS,
      order: ["VM", "CT"],
    },
    {
      kind: "enum",
      key: "provider",
      label: "Protected by",
      words: ["by"],
      values: (e) => e.providers.map((p) => PROVIDER_NAMES[p]),
    },
    {
      kind: "enum",
      key: "job",
      label: "Backup job",
      values: (e) =>
        e.in_backup_job === null ? [] : [e.in_backup_job ? "Yes" : "No"],
      order: ["Yes", "No"],
      freeText: false,
    },
    {
      kind: "number",
      key: "last",
      label: "Last backup",
      words: ["age"],
      unit: "age",
      value: (e) => {
        const at = freshestBackup(e);
        return at === null ? null : (Date.now() / 1000 - at) / 3600;
      },
      presets: [
        { op: "lt", value: 24 },
        { op: "gt", value: 24 },
        { op: "gt", value: 168 },
      ],
    },
  ],
  text: (e) => [e.name, e.vmid],
  textKeys: ["name"],
  hints: [
    { field: "coverage", op: "is", values: [COVERAGE_LABEL.none] },
    { field: "coverage", op: "is", values: [COVERAGE_LABEL.stale] },
    { field: "job", op: "is", values: ["No"] },
  ],
};
