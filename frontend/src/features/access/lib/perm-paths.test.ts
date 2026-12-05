import { describe, expect, it } from "vitest";

import { permPathOptions, type PermPathInventory } from "./perm-paths";

const inventory = (
  over: Partial<PermPathInventory> = {},
): PermPathInventory => ({
  release: "9.2",
  nodes: [{ name: "pve-01", pve_version: "pve-manager/9.2.30/abc" }],
  vmids: [100, 100],
  storages: ["store01"],
  pools: ["pool01"],
  zones: ["zone01"],
  ...over,
});

describe("permPathOptions", () => {
  it("lists the fixed paths and the inventory once each, sorted", () => {
    const paths = permPathOptions(inventory());
    expect(paths).toEqual(
      expect.arrayContaining([
        "/",
        "/access/realm",
        "/mapping/pci",
        "/nodes/pve-01",
        "/vms/100",
        "/storage/store01",
        "/pool/pool01",
        "/sdn/zones/zone01",
        "/sdn/fabrics",
      ]),
    );
    expect(paths.filter((p) => p === "/vms/100")).toHaveLength(1);
    expect(paths).toEqual([...paths].sort());
  });

  it.each([
    [
      "every node has certificates",
      { nodes: [{ name: "pve-01", pve_version: "pve-manager/9.2.26/abc" }] },
      true,
    ],
    [
      "one node is older",
      {
        nodes: [
          { name: "pve-01", pve_version: "pve-manager/9.2.26/abc" },
          { name: "pve-02", pve_version: "pve-manager/9.2.25/abc" },
        ],
      },
      false,
    ],
    ["the release is older", { release: "8.4" }, false],
    [
      "no version is known",
      { release: "", nodes: [{ name: "pve-01", pve_version: "" }] },
      true,
    ],
  ])("certificates path: %s", (_name, over, offered) => {
    const paths = permPathOptions(inventory(over));
    expect(paths.includes("/nodes/pve-01/certificates")).toBe(offered);
  });

  it("leaves /sdn/fabrics out before 9.0", () => {
    expect(permPathOptions(inventory({ release: "8.4" }))).not.toContain(
      "/sdn/fabrics",
    );
  });
});
