import { describe, expect, it } from "vitest";
import { buildServiceRows } from "./ceph-services";
import type { CephMetadata, CephStatus } from "../types/ceph";

const metadata: CephMetadata = {
  nodes: [
    { name: "pve-01", parts: ["19", "2", "2"] },
    { name: "pve-02", parts: ["19", "2", "3"] },
    { name: "pve-03", parts: ["19", "2", "2"] },
  ],
  mon: [
    {
      id: "a@pve-01",
      name: "a",
      host: "pve-01",
      ceph_version_short: "19.2.2",
      service: true,
    },
    {
      id: "b@pve-02",
      name: "b",
      host: "pve-02",
      ceph_version_short: "19.2.2",
      service: true,
    },
  ],
  mgr: [
    {
      id: "x@pve-01",
      name: "x",
      host: "pve-01",
      ceph_version_short: "19.2.2",
      service: true,
    },
    {
      id: "y@pve-03",
      name: "y",
      host: "pve-03",
      ceph_version_short: "19.2.2",
      service: true,
    },
  ],
  mds: [
    {
      id: "m@pve-02",
      name: "m",
      host: "pve-02",
      ceph_version_short: "19.2.2",
      service: true,
    },
    {
      id: "n@pve-03",
      name: "n",
      host: "pve-03",
      addr: "192.0.2.13",
      ceph_version_short: "19.2.2",
      service: true,
    },
    { id: "z@pve-03", name: "z", host: "pve-03", service: true },
  ],
  osd: [
    { id: 0, host: "pve-01", ceph_version_short: "19.2.2" },
    { id: 1, host: "pve-02", ceph_version_short: "19.2.3" },
    { id: 2, host: "pve-02", ceph_version_short: "19.2.2" },
  ],
};

// Only the maps buildServiceRows reads.
const status = {
  quorum_names: ["a"],
  mgrmap: { active_name: "x", standbys: ["y"] },
  fsmap: { by_rank: [{ name: "m", rank: 0, status: "up:active" }] },
} as CephStatus;

describe("buildServiceRows", () => {
  const { newest, nodes } = buildServiceRows(metadata, status);
  const row = (name: string) => nodes.find((n) => n.node === name);

  it("takes the newest installed version and marks daemons behind it", () => {
    expect(newest).toBe("19.2.3");
    // pve-02 has 19.2.3 installed: its 19.2.2 monitor needs a restart.
    expect(row("pve-02")?.mon[0]?.lag).toBe("restart");
    // pve-01 has only 19.2.2: upgrade it first.
    expect(row("pve-01")?.mon[0]?.lag).toBe("upgrade");
    expect(row("pve-02")?.osds.versions).toEqual([
      { version: "19.2.3", count: 1, lag: undefined },
      { version: "19.2.2", count: 1, lag: "restart" },
    ]);
  });

  it("reads each daemon's role from the status maps", () => {
    expect(row("pve-01")?.mon[0]?.detail).toBe("quorum");
    expect(row("pve-02")?.mon[0]?.detail).toBe("outOfQuorum");
    expect(row("pve-01")?.mgr[0]?.detail).toBe("active");
    expect(row("pve-03")?.mgr[0]?.detail).toBe("standby");
    expect(row("pve-02")?.mds[0]?.rank).toMatchObject({
      rank: 0,
      status: "up:active",
    });
    expect(row("pve-03")?.mds[0]?.detail).toBe("standby");
    // No version and no address: Proxmox's "Stopped", not a standby.
    expect(row("pve-03")?.mds[1]?.detail).toBe("stopped");
    expect(row("pve-01")?.osds.count).toBe(1);
  });
});
