import { describe, expect, it } from "vitest";
import {
  busTakes,
  diskFormatFor,
  diskFormatOptions,
  diskFormatSummary,
  diskFormatToSend,
  diskFormatsForStorageType,
} from "./vm-config-constants";

// Offering qcow2 on an RBD store showed a disk "(qcow2)" that came out raw.
describe("diskFormatsForStorageType", () => {
  it.each([
    ["rbd", ["raw"]],
    ["lvmthin", ["raw"]],
    ["nfs", ["qcow2", "raw", "vmdk"]],
    [undefined, ["qcow2", "raw", "vmdk"]],
  ])("a %s store takes %j", (type, want) => {
    expect(diskFormatsForStorageType(type)).toEqual(want);
  });
});

// A file store makes a disk raw when no format is sent; thin LVM refuses
// qcow2, so a raw-only store is left to its own default.
describe("diskFormatFor and diskFormatToSend", () => {
  it.each([
    ["nfs", "qcow2", "qcow2", "qcow2"],
    ["nfs", "vmdk", "vmdk", "vmdk"],
    ["lvmthin", "qcow2", "raw", undefined],
    [undefined, "qcow2", "qcow2", undefined],
  ])(
    "a %s store shows a %s choice as %s and sends %s",
    (type, chosen, shown, sent) => {
      expect(diskFormatFor(type, chosen)).toBe(shown);
      expect(diskFormatToSend(type, chosen)).toBe(sent);
    },
  );
});

// A thick LVM store picks the format itself, qcow2 on Proxmox VE 9 when it keeps
// snapshots as a volume chain, which Nexara cannot see: the dialogs said "raw".
describe("diskFormatOptions and diskFormatSummary", () => {
  it.each([
    [
      "lvm",
      [
        "The store's own: raw, or qcow2 if it keeps snapshots as a volume chain",
      ],
      "the store's format",
    ],
    ["lvmthin", ["Raw disk image (raw)"], "raw"],
    [
      "nfs",
      ["QEMU image (qcow2)", "Raw disk image (raw)", "VMware image (vmdk)"],
      "qcow2",
    ],
  ])(
    "a %s store offers %j and sums a qcow2 choice up as %s",
    (type, offered, summary) => {
      expect(diskFormatOptions(type).map((o) => o.label)).toEqual(offered);
      expect(diskFormatSummary(type, "qcow2")).toBe(summary);
    },
  );
});

// qemu-server's drive formats: IDE and SATA take no iothread and no ro,
// VirtIO Block no ssd, and a flag the bus lacks fails the whole create.
describe("busTakes", () => {
  it.each([
    ["scsi", true, true],
    ["ide", true, false],
    ["sata", true, false],
    ["virtio", false, true],
  ])("a %s disk takes ssd: %s, iothread and ro: %s", (bus, ssd, iothread) => {
    expect(busTakes(bus, "ssd")).toBe(ssd);
    expect(busTakes(bus, "iothread")).toBe(iothread);
    expect(busTakes(bus, "ro")).toBe(iothread);
  });
});

// GET /nodes/{node}/storage?format=1 answers per store; it wins over the type table.
describe("the node's formats for a store", () => {
  const raw = { supported: ["raw", "subvol"], default: "raw" };
  const chain = { supported: ["raw", "qcow2"], default: "raw" };
  const dir = { supported: ["raw", "qcow2", "vmdk"], default: "raw" };

  it.each([
    ["btrfs", raw, ["raw"], undefined, "raw"],
    ["lvm", chain, ["raw", "qcow2"], "qcow2", "qcow2"],
    ["dir", dir, ["raw", "qcow2", "vmdk"], "qcow2", "qcow2"],
    [
      "x",
      { supported: ["vmdk"], default: "vmdk" },
      ["vmdk"],
      undefined,
      "vmdk",
    ],
    ["dir", undefined, ["qcow2", "raw", "vmdk"], "qcow2", "qcow2"],
  ])(
    "a %s store (%j) offers %j; untouched it sends %s and shows %s",
    (type, formats, offered, sent, shown) => {
      expect([...diskFormatsForStorageType(type, formats)].sort()).toEqual(
        [...offered].sort(),
      );
      // "" is the dialogs' not-yet-picked: qcow2 if taken, else raw, else the default.
      expect(diskFormatToSend(type, "", formats)).toBe(sent);
      expect(diskFormatFor(type, "", formats)).toBe(shown);
    },
  );

  it("sends a choice the store takes and falls back from one it does not", () => {
    expect(diskFormatFor("lvm", "qcow2", chain)).toBe("qcow2");
    expect(diskFormatFor("btrfs", "qcow2", raw)).toBe("raw");
    expect(diskFormatOptions("lvm", chain).map((o) => o.value)).toEqual([
      "raw",
      "qcow2",
    ]);
  });
});
