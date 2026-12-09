import type { ListSearchSchema } from "@/lib/list-search/types";
import { TYPE_SYNONYMS } from "@/features/inventory/lib/inventory-search";
import type { PVEBackupArchiveListed } from "../types/backup";

/** The Guest of an archive whose VMID no guest on its cluster holds. */
export const NO_GUEST = "None";

/** Hours since a Unix time in seconds. */
const hoursSince = (unixSeconds: number) =>
  (Date.now() / 1000 - unixSeconds) / 3600;

/** The Proxmox VE archive list's search. */
export const archiveSearch: ListSearchSchema<PVEBackupArchiveListed> = {
  fields: [
    {
      kind: "enum",
      key: "guest",
      label: "Guest",
      values: (a) => [a.guest_name ?? NO_GUEST],
      synonyms: { orphan: NO_GUEST, orphaned: NO_GUEST },
    },
    {
      kind: "enum",
      key: "cluster",
      label: "Cluster",
      values: (a) => [a.cluster_name],
    },
    {
      kind: "enum",
      key: "storage",
      label: "Storage",
      words: ["store"],
      values: (a) => [a.storage],
    },
    {
      kind: "enum",
      key: "node",
      label: "Node",
      words: ["host"],
      values: (a) => (a.node !== "" ? [a.node] : []),
    },
    {
      kind: "enum",
      key: "type",
      label: "Type",
      values: (a) =>
        a.guest_type === "lxc" ? ["CT"] : a.guest_type === "qemu" ? ["VM"] : [],
      synonyms: TYPE_SYNONYMS,
      order: ["VM", "CT"],
    },
    {
      kind: "enum",
      key: "format",
      label: "Format",
      values: (a) => (a.format !== "" ? [a.format] : []),
    },
    {
      kind: "enum",
      key: "protected",
      label: "Protected",
      values: (a) => [a.protected ? "Yes" : "No"],
      order: ["Yes", "No"],
      freeText: false,
    },
    {
      kind: "number",
      key: "taken",
      label: "Taken",
      words: ["age", "time"],
      unit: "age",
      value: (a) => hoursSince(a.ctime),
      presets: [
        { op: "lt", value: 24 },
        { op: "lt", value: 168 },
        { op: "gt", value: 168 },
        { op: "gt", value: 720 },
      ],
    },
  ],
  text: (a) => [a.vmid, a.notes],
  textKeys: ["name"],
  hints: [
    { field: "guest", op: "is", values: [NO_GUEST] },
    { field: "taken", op: "gt", value: 720 },
    { field: "protected", op: "is", values: ["Yes"] },
  ],
};
