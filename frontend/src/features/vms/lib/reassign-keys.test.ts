import { describe, expect, it } from "vitest";
import type { VMResponse } from "@/types/api";
import { freeIndex, reassignTargets } from "./reassign-keys";

const guest = (over: Partial<VMResponse>): VMResponse =>
  ({
    id: "g1",
    node_id: "n1",
    vmid: 101,
    type: "qemu",
    template: false,
    ...over,
  }) as VMResponse;

describe("freeIndex", () => {
  it.each([
    ["an empty config", {}, "scsi", 30, 0],
    ["a gap", { scsi0: "a", scsi2: "b" }, "scsi", 30, 1],
    ["unused disks count as taken", { unused0: "a" }, "unused", 255, 1],
    ["another bus is not in the way", { virtio0: "a" }, "scsi", 30, 0],
    [
      "every slot taken",
      { ide0: "a", ide1: "b", ide2: "c", ide3: "d" },
      "ide",
      3,
      null,
    ],
  ])("%s", (_, config, bus, max, want) => {
    expect(freeIndex(config, bus, max)).toBe(want);
  });
});

describe("reassignTargets", () => {
  it("keeps the same kind on the same node, never the guest itself or a template", () => {
    const guests = [
      guest({ id: "self", vmid: 101 }),
      guest({ id: "ok", vmid: 103 }),
      guest({ id: "tpl", vmid: 102, template: true }),
      guest({ id: "other-node", vmid: 104, node_id: "n2" }),
      guest({ id: "ct", vmid: 105, type: "lxc" }),
    ];
    const got = reassignTargets(guests, { id: "self", nodeId: "n1" }, "qemu");
    expect(got.map((g) => g.id)).toEqual(["ok"]);
  });
});
