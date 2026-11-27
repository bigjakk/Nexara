import { describe, expect, it } from "vitest";
import { networkSuggestions } from "./dc-options";

describe("networkSuggestions", () => {
  // One per network, IPv6 as well (Proxmox's selector offers cidr6 too).
  it.each([
    [
      "IPv4 and IPv6 interfaces of two nodes",
      [
        { cidr: "192.0.2.11/24", cidr6: "2001:db8::11/64" },
        { cidr: "192.0.2.12/24", cidr6: "2001:DB8:0:0:0:0:0:12/64" },
      ],
      ["192.0.2.0/24", "2001:db8::/64"],
    ],
    [
      "a prefix inside a group, and the longest zero run compressed",
      [{ cidr6: "2001:db8:0:1234::5/56" }],
      ["2001:db8:0:1200::/56"],
    ],
    ["an address that is not one", [{ cidr6: "2001:db8::1::2/64" }], []],
  ])("%s", (_name, interfaces, want) => {
    expect(networkSuggestions([{ interfaces }])).toEqual(want);
  });
});
