import { describe, expect, it } from "vitest";
import { filterRows } from "@/lib/list-search/engine";
import { parseTyped } from "@/lib/list-search/parse";
import type { InventoryRow } from "../types/inventory";
import { inventorySearch } from "./inventory-search";

function row(overrides: Partial<InventoryRow>): InventoryRow {
  return {
    key: "",
    id: "",
    type: "vm",
    name: "",
    status: "running",
    clusterName: "cluster01",
    clusterId: "c1",
    nodeName: "pve-01",
    vmid: null,
    cpuCount: 1,
    memTotal: 0,
    diskTotal: 0,
    uptime: 0,
    tags: "",
    haState: "",
    pool: "",
    template: false,
    ostype: "",
    configOstype: "",
    cpuPercent: null,
    memPercent: null,
    diskReadBps: null,
    diskWriteBps: null,
    netInBps: null,
    netOutBps: null,
    ...overrides,
  };
}

const rows = [
  row({
    key: "vm-1",
    name: "web01",
    vmid: 100,
    cpuCount: 4,
    uptime: 172800,
    tags: "web;prod",
    cpuPercent: 85,
  }),
  row({
    key: "vm-2",
    name: "db01",
    status: "stopped",
    nodeName: "pve-02",
    vmid: 101,
    cpuCount: 8,
    tags: "prod",
    cpuPercent: 0,
  }),
  row({
    key: "ct-1",
    name: "dns01",
    type: "ct",
    vmid: 200,
    cpuCount: 2,
    uptime: 1800,
    tags: "dns",
    cpuPercent: 15,
  }),
  row({
    key: "vm-3",
    name: "linux09",
    runState: "suspended",
    nodeName: "pve-02",
    vmid: 109,
    uptime: 900,
    cpuPercent: 1,
  }),
  row({
    key: "vm-4",
    name: "tmpl01",
    status: "stopped",
    nodeName: "pve-03",
    vmid: 900,
    template: true,
  }),
  row({
    key: "node-1",
    name: "pve-01",
    type: "node",
    status: "online",
    cpuCount: 16,
    uptime: 604800,
    cpuPercent: 55,
  }),
];

// The search syntax as the guest table has always read it, and how the
// fields read a row: a halted VM, type words, tags in one string, a stopped
// guest's empty readings.
describe("inventorySearch", () => {
  it.each<[string, string[]]>([
    ["status:running", ["vm-1", "ct-1", "vm-3"]],
    ["status:asleep", ["vm-3"]],
    ["type:lxc", ["ct-1"]],
    ["!type:node", ["vm-1", "vm-2", "ct-1", "vm-3", "vm-4"]],
    ["type:vm,ct", ["vm-1", "vm-2", "ct-1", "vm-3", "vm-4"]],
    ["tags:prod", ["vm-1", "vm-2"]],
    ["cores>4", ["vm-2", "node-1"]],
    ["uptime<1h", ["ct-1", "vm-3"]],
    ["cpu>80%", ["vm-1"]],
    ["vmid:109", ["vm-3"]],
    ["vmid:10", []],
    ["template:yes", ["vm-4"]],
    // Yes/No values are not plain text: "fal" is no row's word.
    ["fal", []],
    ["web prod", ["vm-1"]],
    ["pve-02 db", ["vm-2"]],
  ])("%s", (text, want) => {
    const query = parseTyped(inventorySearch, rows, text);
    expect(filterRows(inventorySearch, rows, query).map((r) => r.key)).toEqual(
      want,
    );
  });
});
