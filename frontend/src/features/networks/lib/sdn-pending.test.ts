import { describe, expect, it } from "vitest";
import { sdnStaged } from "./sdn-pending";

// The grids show what an apply will make live (pve-manager Utils.js
// render_sdn_pending), from the pending view's shape (pve-network SDN.pm
// pending_config): a new object's keys are under pending alone.
describe("sdnStaged", () => {
  it.each([
    [
      "a new object takes its values from pending",
      {
        vnet: "vnet01",
        type: "vnet",
        pending: { zone: "zone01", tag: 100 },
        state: "new",
      },
      { vnet: "vnet01", type: "vnet", zone: "zone01", tag: 100 },
    ],
    [
      "a changed key reads the staged value",
      {
        zone: "zone01",
        type: "simple",
        mtu: 1450,
        pending: { mtu: 1500 },
        state: "changed",
      },
      { zone: "zone01", type: "simple", mtu: 1500 },
    ],
    [
      "a key staged as deleted is blank",
      {
        zone: "zone01",
        type: "simple",
        dns: "dns01",
        pending: { dns: "deleted" },
        state: "changed",
      },
      { zone: "zone01", type: "simple" },
    ],
    [
      "a deleted object keeps its applied values",
      {
        zone: "zone01",
        type: "simple",
        mtu: 1450,
        pending: {},
        state: "deleted",
      },
      { zone: "zone01", type: "simple", mtu: 1450 },
    ],
  ])("%s", (_name, row, want) => {
    expect(sdnStaged(row)).toMatchObject(want);
    for (const key of Object.keys(row)) {
      if (!(key in want) && key !== "pending" && key !== "state") {
        expect(sdnStaged(row)).not.toHaveProperty(key);
      }
    }
  });

  it("reads a staged key under the row's own name", () => {
    expect(
      sdnStaged(
        {
          vnet: "vnet01",
          isolate: 0,
          pending: { "isolate-ports": 1 },
          state: "changed",
        },
        { "isolate-ports": "isolate" },
      ),
    ).toMatchObject({ isolate: 1 });
  });
});
