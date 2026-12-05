import { describe, expect, it } from "vitest";
import { makeVM } from "@/test/cluster.fixtures";
import {
  activeFilterCount,
  defaultFilters,
  filterGuests,
} from "./bulk-filters";

const guests = [
  makeVM({ vmid: 101, name: "linux01", status: "running", tags: "web;prod" }),
  makeVM({ vmid: 102, name: "linux02", status: "stopped", tags: "web" }),
  makeVM({
    vmid: 200,
    name: "win01",
    type: "lxc",
    status: "running",
    pool: "pool01",
    ha_state: "started",
  }),
  makeVM({ vmid: 300, name: "tmpl01", template: true }),
];

const ids = (found: { vmid: number }[]) => found.map((g) => g.vmid);

describe("bulk filters", () => {
  // Proxmox's window opens start on the stopped guests, shutdown on the
  // running ones, and suspend on running VMs.
  it.each([
    ["startall", { status: "stopped", type: "" }],
    ["stopall", { status: "running", type: "" }],
    ["suspendall", { status: "running", type: "qemu" }],
    ["migrateall", { status: "", type: "" }],
  ] as const)("%s starts from %j", (action, want) => {
    expect(defaultFilters(action)).toMatchObject(want);
  });

  it.each([
    ["no filter keeps all but templates", {}, [101, 102, 200]],
    ["name, ignoring case", { name: "LINUX" }, [101, 102]],
    ["status", { status: "stopped" }, [102]],
    ["type", { type: "lxc" }, [200]],
    ["pool", { pools: ["pool01"] }, [200]],
    ["HA status", { haStates: ["started"] }, [200]],
    ["include tags: any of them", { includeTags: ["prod", "db"] }, [101]],
    ["exclude tags: none of them", { excludeTags: ["prod"] }, [102, 200]],
  ])("%s", (_name, change, want) => {
    const f = { ...defaultFilters("migrateall"), ...change };
    expect(ids(filterGuests(guests, f, "stopall"))).toEqual(want);
  });

  // A template cannot be started, stopped or suspended, but can be migrated.
  it("keeps templates for migrate only", () => {
    const f = defaultFilters("migrateall");
    expect(ids(filterGuests(guests, f, "migrateall"))).toEqual([
      101, 102, 200, 300,
    ]);
    expect(ids(filterGuests(guests, f, "startall"))).toEqual([101, 102, 200]);
  });

  it("counts the set filters", () => {
    expect(activeFilterCount(defaultFilters("migrateall"))).toBe(0);
    expect(activeFilterCount(defaultFilters("suspendall"))).toBe(2);
  });
});
