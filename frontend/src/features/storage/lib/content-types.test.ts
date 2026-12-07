import { describe, expect, it } from "vitest";
import { contentAllows, contentChoices, usesVolumeType } from "./content-types";

// Proxmox's contentAllows (Utils.js): a generic type allows its volume types
// and is allowed by any of them; a list or a comma separated string.
describe("contentAllows", () => {
  it.each([
    ["images,rootdir", "images", true],
    ["images,rootdir", "iso", false],
    [["iso", "backup"], "backup", true],
    ["images", "vm-vol", true],
    ["images", "vm-state", true],
    ["rootdir", "ct-vol", true],
    ["rootdir", "vm-vol", false],
    ["vm-vol", "images", true],
    ["ct-vol", "rootdir", true],
    ["ct-vol", "images", false],
    ["", "images", false],
    [[], "images", false],
  ] as const)("%j allows %s: %s", (content, type, want) => {
    expect(contentAllows(content, type)).toBe(want);
  });
});

describe("contentChoices", () => {
  it("puts each volume type after its generic type, and labels the generic ones", () => {
    const got = contentChoices(["images", "rootdir", "iso"], true);
    expect(got.map((c) => c.value)).toEqual([
      "images",
      "vm-vol",
      "vm-state",
      "rootdir",
      "ct-vol",
      "iso",
    ]);
    expect(got[0]?.label).toBe("Disk images (all VM)");
    expect(
      contentChoices(["images", "iso"], false).map((c) => c.value),
    ).toEqual(["images", "iso"]);
    // iSCSI Direct takes vm-vol but not vm-state.
    expect(
      contentChoices(["images"], true, ["vm-state"]).map((c) => c.value),
    ).toEqual(["images", "vm-vol"]);
    expect(usesVolumeType(["iso", "vm-vol"])).toBe(true);
    expect(usesVolumeType(["images"])).toBe(false);
  });
});
