import { describe, expect, it } from "vitest";
import {
  maxDepthLimit,
  nsDepth,
  nsLabel,
  nsName,
  nsParent,
  pbsGroupKey,
  pbsSnapshotKey,
} from "./pbs-namespace";

describe("a namespace's parts", () => {
  it.each([
    ["", "Root namespace", "", "", 0],
    ["ns01", "ns01", "", "ns01", 1],
    ["ns01/ns02", "ns01/ns02", "ns01", "ns02", 2],
  ])("%j", (ns, label, parent, name, depth) => {
    expect([nsLabel(ns), nsParent(ns), nsName(ns), nsDepth(ns)]).toEqual([
      label,
      parent,
      name,
      depth,
    ]);
  });
});

// PBS's NamespaceMaxDepthReduced: 7 less the deeper of the two namespaces.
it.each<[(string | undefined)[], number]>([
  [[], 7],
  [["", undefined], 7],
  [["ns01", "ns01/ns02"], 5],
])("maxDepthLimit(%j) is %i", (namespaces, want) => {
  expect(maxDepthLimit(...namespaces)).toBe(want);
});

it("keys a snapshot by its datastore and namespace too", () => {
  const snap = {
    pbs_server_id: "pbs-1",
    datastore: "datastore01",
    backup_type: "ct",
    backup_id: "100",
    backup_time: 1700000000,
  };
  const inNs = { ...snap, ns: "ns01" };
  const otherStore = { ...snap, datastore: "datastore02" };
  const later = { ...snap, backup_time: 1700000001 };
  const keys = [snap, inNs, otherStore, later].map(pbsSnapshotKey);
  expect(new Set(keys).size).toBe(4);
  expect(pbsSnapshotKey({ ...snap, ns: "" })).toBe(pbsSnapshotKey(snap));
  // A group's key leaves out the time and keeps the namespace.
  expect(pbsGroupKey(later)).toBe(pbsGroupKey(snap));
  expect(pbsGroupKey(inNs)).not.toBe(pbsGroupKey(snap));
});
