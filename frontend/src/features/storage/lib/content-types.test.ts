import { describe, expect, it } from "vitest";
import { contentAllows } from "./content-types";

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
