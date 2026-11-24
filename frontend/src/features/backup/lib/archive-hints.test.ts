import { describe, expect, it } from "vitest";
import { notesNameAnother } from "./archive-hints";

// Only a note that is a single name, as Proxmox's {{guestname}} template
// writes it, counts; one that differs from the guest's counts, unless it is a
// number or a name the caller knows is not a guest's.
describe("notesNameAnother", () => {
  it.each([
    ["its own name", "linux07", "linux07", [], null],
    ["its own name in another case", "LINUX07", "linux07", [], null],
    ["another guest's name", "linux03", "linux07", [], "linux03"],
    [
      "another name, more lines below",
      "linux03\nbefore the upgrade",
      "linux07",
      [],
      "linux03",
    ],
    ["a sentence", "before kernel upgrade", "linux07", [], null],
    ["a number, from {{vmid}}", "107", "linux07", [], null],
    ["a node's name, from {{node}}", "pve-02", "linux07", ["pve-02"], null],
    ["an empty note", "", "linux07", [], null],
    ["no guest holds the VMID", "linux03", null, [], null],
  ] as const)("%s", (_, notes, guest, notGuests, want) => {
    expect(notesNameAnother(notes, guest, notGuests)).toBe(want);
  });
});
