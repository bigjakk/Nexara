import i18n from "@/lib/i18n";
import { HALTED_STATES, haltedState } from "@/lib/guest-state";
import type { ListSearchSchema } from "@/lib/list-search/types";
import type { InventoryRow, ResourceType } from "../types/inventory";

const TYPE_LABEL: Record<ResourceType, string> = {
  vm: "VM",
  ct: "CT",
  node: "Node",
};

export const STATUS_ORDER = [
  "Running",
  "Stopped",
  "Paused",
  "Suspended",
  "Online",
  "Offline",
  "Unknown",
];

const capitalize = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);

/** A halted VM's state as the table says it: "Asleep", "I/O error". */
const haltedLabel = (state: string) => i18n.t(`vms:runState.${state}`);

let statusWords: Record<string, string> | undefined;

/** `up`, `off`, and each halted state's key (`status:io-error`). */
function statusSynonyms(): Record<string, string> {
  statusWords ??= {
    up: "Running",
    down: "Stopped",
    off: "Stopped",
    ...Object.fromEntries(HALTED_STATES.map((s) => [s, haltedLabel(s)])),
  };
  return statusWords;
}

/**
 * A guest's state as the search reads it. A VM that is up but halted answers
 * both to Running and to its own state, as `status:running` always found it.
 */
export function statusValues(status: string, runState?: string): string[] {
  const halted = haltedState(status, runState);
  const word = capitalize(status.toLowerCase());
  return halted ? [word, haltedLabel(halted)] : [word];
}

/** Other words for a guest's type: `vms`, `lxc`, `container`. */
export const TYPE_SYNONYMS: Readonly<Record<string, string>> = {
  vms: "VM",
  qemu: "VM",
  ct: "CT",
  cts: "CT",
  lxc: "CT",
  container: "CT",
  containers: "CT",
  nodes: "Node",
  host: "Node",
  hosts: "Node",
};

/** A stopped guest measures nothing, as its dash in the table says. */
const live = (row: InventoryRow, value: number | null) =>
  row.status === "stopped" ? null : value;

/** The guest and node table's search. */
export const inventorySearch: ListSearchSchema<InventoryRow> = {
  fields: [
    {
      kind: "enum",
      key: "status",
      label: "Status",
      words: ["state"],
      values: (row) => statusValues(row.status, row.runState),
      get synonyms() {
        return statusSynonyms();
      },
      order: STATUS_ORDER,
    },
    {
      kind: "enum",
      key: "type",
      label: "Type",
      words: ["kind"],
      values: (row) => [TYPE_LABEL[row.type]],
      synonyms: TYPE_SYNONYMS,
      order: ["VM", "CT", "Node"],
    },
    {
      kind: "enum",
      key: "node",
      label: "Node",
      words: ["host"],
      values: (row) => (row.nodeName ? [row.nodeName] : []),
    },
    {
      kind: "enum",
      key: "cluster",
      label: "Cluster",
      values: (row) => (row.clusterName ? [row.clusterName] : []),
    },
    {
      kind: "enum",
      key: "tag",
      label: "Tag",
      words: ["tags"],
      values: (row) => row.tags.split(/[;,\s]+/).filter(Boolean),
    },
    {
      kind: "enum",
      key: "pool",
      label: "Pool",
      values: (row) => (row.pool ? [row.pool] : []),
    },
    {
      kind: "enum",
      key: "ha",
      label: "HA state",
      values: (row) => (row.haState ? [row.haState] : []),
    },
    {
      kind: "enum",
      key: "vmid",
      label: "VMID",
      values: (row) => (row.vmid !== null ? [String(row.vmid)] : []),
      exact: true,
      facet: false,
    },
    {
      kind: "enum",
      key: "template",
      label: "Template",
      // A node is no template either: the field shows only where some are.
      values: (row) => [row.template ? "Yes" : "No"],
      synonyms: { true: "Yes", false: "No" },
      order: ["Yes", "No"],
      freeText: false,
    },
    {
      kind: "number",
      key: "cpu",
      label: "CPU",
      unit: "percent",
      value: (row) => live(row, row.cpuPercent),
      presets: [
        { op: "gt", value: 80 },
        { op: "gt", value: 50 },
        { op: "lt", value: 10 },
      ],
    },
    {
      kind: "number",
      key: "mem",
      label: "Memory",
      words: ["memory", "ram"],
      unit: "percent",
      value: (row) => live(row, row.memPercent),
      presets: [
        { op: "gt", value: 90 },
        { op: "gt", value: 80 },
        { op: "lt", value: 25 },
      ],
    },
    {
      kind: "number",
      key: "cpus",
      label: "CPUs",
      words: ["cores"],
      unit: "count",
      value: (row) => row.cpuCount,
      presets: [
        { op: "gt", value: 4 },
        { op: "gt", value: 8 },
        { op: "lt", value: 2 },
      ],
    },
    {
      kind: "number",
      key: "uptime",
      label: "Uptime",
      unit: "duration",
      value: (row) => (row.uptime > 0 ? row.uptime : null),
      presets: [
        { op: "lt", value: 3600 },
        { op: "gt", value: 7 * 86400 },
        { op: "gt", value: 30 * 86400 },
      ],
    },
  ],
  text: (row) => [row.name, row.vmid],
  textKeys: ["name"],
  hints: [
    { field: "status", op: "is", values: ["Stopped"] },
    { field: "cpu", op: "gt", value: 80 },
    { field: "mem", op: "gt", value: 90 },
  ],
};
