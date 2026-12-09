import type { ListSearchSchema } from "@/lib/list-search/types";

/**
 * A small list for the list-search tests: four guests on three nodes, with
 * tags, a CPU reading (none for the stopped one) and an uptime.
 */
export interface Row {
  name: string;
  node: string;
  status: string;
  tags: string[];
  cpu: number | null;
  uptime: number | null;
}

export const schema: ListSearchSchema<Row> = {
  fields: [
    {
      kind: "enum",
      key: "status",
      label: "Status",
      words: ["state"],
      values: (r) => [r.status],
      synonyms: { off: "Stopped" },
      order: ["Running", "Stopped"],
    },
    { kind: "enum", key: "node", label: "Node", values: (r) => [r.node] },
    {
      kind: "enum",
      key: "tag",
      label: "Tag",
      words: ["tags"],
      values: (r) => r.tags,
    },
    {
      kind: "number",
      key: "cpu",
      label: "CPU",
      unit: "percent",
      value: (r) => r.cpu,
      presets: [{ op: "gt", value: 80 }],
    },
    {
      kind: "number",
      key: "uptime",
      label: "Uptime",
      unit: "duration",
      value: (r) => r.uptime,
      presets: [{ op: "gt", value: 86400 }],
    },
  ],
  text: (r) => [r.name],
  textKeys: ["name"],
  hints: [{ field: "status", op: "is", values: ["Stopped"] }],
};

const row = (
  name: string,
  node: string,
  status: string,
  tags: string[],
  cpu: number | null,
  uptime: number | null,
): Row => ({ name, node, status, tags, cpu, uptime });

export const rows = [
  row("web01", "pve-01", "Running", ["prod"], 91, 200000),
  row("web02", "pve-02", "Stopped", ["dev"], null, null),
  row("linux01", "pve-02", "Running", ["prod", "web"], 12, 3000),
  row("win01", "pve-03", "Running", [], 55, 90000),
];
