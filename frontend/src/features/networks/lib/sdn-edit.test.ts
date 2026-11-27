import { describe, expect, it } from "vitest";
import { sdnUpdateBody, subnetCIDR } from "./sdn-edit";

describe("sdnUpdateBody", () => {
  const ranges = [
    "start-address=192.0.2.10,end-address=192.0.2.20",
    "start-address=192.0.2.30,end-address=192.0.2.40",
  ];
  it.each([
    [
      "changed fields only",
      { gateway: "192.0.2.1", snat: 1 },
      { gateway: "192.0.2.2", snat: 1 },
      { gateway: "192.0.2.2" },
    ],
    ["nothing changed", { gateway: "192.0.2.1" }, { gateway: "192.0.2.1" }, {}],
    [
      "an emptied field is deleted",
      { alias: "lab", tag: 5 },
      { alias: "", tag: 0 },
      { delete: ["alias", "tag"] },
    ],
    [
      "an unticked flag is deleted",
      { snat: 1 },
      { snat: 0 },
      { delete: ["snat"] },
    ],
    [
      "a field never set is not deleted",
      { alias: undefined },
      { alias: "" },
      {},
    ],
    [
      "ranges are sent whole when one changes",
      { "dhcp-range": ranges },
      { "dhcp-range": [ranges[0]] },
      { "dhcp-range": [ranges[0]] },
    ],
    [
      "ranges unchanged are left out",
      { "dhcp-range": ranges },
      { "dhcp-range": [...ranges] },
      {},
    ],
    [
      "an emptied range list is deleted",
      { "dhcp-range": ranges },
      { "dhcp-range": [] },
      { delete: ["dhcp-range"] },
    ],
  ])("%s", (_name, opened, draft, want) => {
    expect(sdnUpdateBody(opened, draft, {}, "9.0.0")).toEqual(want);
  });

  it("names a renamed option in delete", () => {
    expect(
      sdnUpdateBody(
        { isolate: 1 },
        { isolate: 0 },
        { isolate: "isolate-ports" },
        "9.0.0",
      ),
    ).toEqual({
      delete: ["isolate-ports"],
    });
  });
});

// The subnet grid shows Proxmox's cidr; without one, the id read as
// pve-network splits it, colons and all for IPv6.
describe("subnetCIDR", () => {
  it.each([
    [{ subnet: "zone01-192.0.2.0-24", cidr: "192.0.2.0/24" }, "192.0.2.0/24"],
    [{ subnet: "zone01-192.0.2.0-24" }, "192.0.2.0/24"],
    [{ subnet: "zone01-2001:db8::-64" }, "2001:db8::/64"],
    [{ subnet: "odd" }, "odd"],
  ])("%j reads %s", (subnet, want) => {
    expect(subnetCIDR(subnet)).toBe(want);
  });
});
