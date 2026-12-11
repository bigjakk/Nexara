import { describe, expect, it } from "vitest";
import { filterRows } from "@/lib/list-search/engine";
import { makeStorage } from "@/test/storage.fixtures";
import { storeGroups, storeRows } from "./store-rows";
import { storeSearch, type StoreItem } from "./store-search";

const items: StoreItem[] = storeGroups(
  storeRows(
    [
      makeStorage({
        id: "a",
        storage: "store01",
        type: "lvmthin",
        content: "images,rootdir",
      }),
      makeStorage({
        id: "b",
        storage: "store02",
        type: "dir",
        content: "iso,backup",
      }),
    ],
    new Map([["n1", "pve-01"]]),
  ),
).map((group) => ({ group, clusterId: "c1", clusterName: "cluster01" }));

// The type and content words are Proxmox's names, not the labels shown.
describe("storeSearch synonyms", () => {
  it.each([
    ["type:lvmthin", ["store01"]],
    ["content:images", ["store01"]],
  ])("%s", (text, want) => {
    const found = filterRows(storeSearch, items, {
      filters: [],
      text: `${text} `,
    });
    expect(found.map((i) => i.group.lead.pool.storage)).toEqual(want);
  });
});
