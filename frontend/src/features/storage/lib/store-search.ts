import type { ListSearchSchema } from "@/lib/list-search/types";
import { STORAGE_TYPE_LABELS } from "../types/storage";
import {
  CONTENT_KIND_WORDS,
  contentKindPlural,
  contentKinds,
  sortContentKinds,
  STATE_LABEL,
  storageTypeLabel,
  type StoreGroup,
} from "./store-rows";

/** A store as the Storage page's search reads it: its definition, and its cluster. */
export interface StoreItem {
  group: StoreGroup;
  clusterId: string;
  clusterName: string;
}

/**
 * Proxmox's type names as words for the labels: `lvmthin` is LVM-Thin. A
 * label typed in full wins over a type name (`zfs` is ZFS, not ZFS over iSCSI).
 */
const TYPE_WORDS: Readonly<Record<string, string>> = Object.fromEntries(
  Object.entries(STORAGE_TYPE_LABELS).filter(
    ([type, label]) => type !== label.toLowerCase(),
  ),
);

/** The Storage page's search, over each storage definition of the clusters in view. */
export const storeSearch: ListSearchSchema<StoreItem> = {
  fields: [
    {
      kind: "enum",
      key: "type",
      label: "Type",
      values: (item) => [storageTypeLabel(item.group.lead.pool.type)],
      synonyms: TYPE_WORDS,
    },
    {
      kind: "enum",
      key: "content",
      label: "Content",
      words: ["holds"],
      values: (item) =>
        sortContentKinds(contentKinds(item.group.lead.pool.content)).map(
          contentKindPlural,
        ),
      synonyms: CONTENT_KIND_WORDS,
    },
    {
      kind: "enum",
      key: "node",
      label: "Node",
      words: ["host"],
      // A shared store is on every node that reports it.
      values: (item) =>
        item.group.rows.flatMap((row) =>
          row.nodeName !== "" ? [row.nodeName] : (row.sharedOn ?? []),
        ),
    },
    {
      kind: "enum",
      key: "shared",
      label: "Shared",
      values: (item) => [item.group.lead.pool.shared ? "Yes" : "No"],
      order: ["Yes", "No"],
      freeText: false,
    },
    {
      kind: "enum",
      key: "state",
      label: "State",
      words: ["status"],
      values: (item) => [STATE_LABEL[item.group.state]],
      order: [STATE_LABEL.active, STATE_LABEL.inactive, STATE_LABEL.disabled],
    },
    {
      kind: "number",
      key: "used",
      label: "Used",
      words: ["usage", "full"],
      unit: "percent",
      value: (item) => item.group.lead.percent,
      presets: [
        { op: "gt", value: 75 },
        { op: "gt", value: 90 },
        { op: "lt", value: 25 },
      ],
    },
    {
      kind: "enum",
      key: "cluster",
      label: "Cluster",
      values: (item) => [item.clusterName],
    },
  ],
  text: (item) => [item.group.lead.pool.storage],
  textKeys: ["name"],
  hints: [
    { field: "used", op: "gt", value: 75 },
    { field: "state", op: "is", values: [STATE_LABEL.inactive] },
  ],
};
