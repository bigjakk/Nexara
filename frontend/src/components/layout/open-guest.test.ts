import { expect, it } from "vitest";
import { openGuest } from "./open-guest";

// The tree links a guest as qemu/lxc, everything else as vm/ct: both are the
// same guest, and nothing else under /inventory is one.
it.each([
  ["/inventory/qemu/c1/v1", { clusterId: "c1", guestId: "v1" }],
  ["/inventory/ct/c1/v1", { clusterId: "c1", guestId: "v1" }],
  ["/inventory", null],
  ["/clusters/c1/nodes/n1", null],
])("reads %s as %j", (pathname, guest) => {
  expect(openGuest(pathname)).toEqual(guest);
});
