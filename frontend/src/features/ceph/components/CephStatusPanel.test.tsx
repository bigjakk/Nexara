import { describe, expect, it } from "vitest";
import { render, screen } from "@testing-library/react";

import { CephStatusPanel } from "./CephStatusPanel";
import type { CephPGStateCount, CephStatus } from "../types/ceph";

function status(
  pgs: CephPGStateCount[],
  health: CephStatus["health"] = { status: "HEALTH_OK", checks: [] },
): CephStatus {
  return {
    health,
    pgmap: {
      bytes_used: 0,
      bytes_avail: 0,
      bytes_total: 0,
      read_bytes_sec: 0,
      write_bytes_sec: 0,
      read_op_per_sec: 0,
      write_op_per_sec: 0,
      num_pgs: pgs.reduce((n, s) => n + s.count, 0),
      pgs_by_state: pgs,
    },
    osdmap: {
      num_osds: 3,
      num_up_osds: 3,
      num_in_osds: 3,
      full: false,
      nearfull: false,
    },
    monmap: { num_mons: 3 },
  };
}

// D9: whether every PG is active+clean is read off the panel, and when not,
// each state with its count, worst first.
describe("the placement groups stat", () => {
  it.each([
    {
      name: "all clean, scrubbing included",
      pgs: [
        { state_name: "active+clean", count: 95 },
        { state_name: "active+clean+scrubbing+deep", count: 2 },
      ],
      want: "All active+clean",
    },
    {
      name: "degraded beside clean",
      pgs: [
        { state_name: "active+clean", count: 81 },
        { state_name: "active+undersized+degraded", count: 16 },
      ],
      want: "16 active+undersized+degraded, 81 active+clean",
    },
    {
      name: "mixed",
      pgs: [
        { state_name: "active+clean", count: 19 },
        { state_name: "active+undersized+degraded", count: 76 },
        { state_name: "peering", count: 2 },
      ],
      want: "2 peering, 76 active+undersized+degraded, 19 active+clean",
    },
  ])("$name", ({ pgs, want }) => {
    render(<CephStatusPanel status={status(pgs)} />);
    expect(screen.getByText("97")).toBeInTheDocument();
    expect(screen.getByText(want)).toBeInTheDocument();
  });
});

// 12.10: Ceph leaves a muted check out of its status, and Proxmox's Status
// panel fades it: it is listed as Muted and not counted as raised.
describe("a muted health check", () => {
  it("reads Muted and is not counted as raised", () => {
    render(
      <CephStatusPanel
        status={status([{ state_name: "active+clean", count: 97 }], {
          status: "HEALTH_WARN",
          checks: [
            {
              type: "OSD_DOWN",
              severity: "HEALTH_WARN",
              message: "1 osds down",
              detail: [],
            },
            {
              type: "MON_DISK_LOW",
              severity: "HEALTH_WARN",
              message: "mon pve-01 is low on space",
              detail: [],
              muted: true,
            },
          ],
        })}
      />,
    );
    expect(
      screen.getByText("1 health check raised, 1 muted"),
    ).toBeInTheDocument();
    const muted = screen.getByText("mon pve-01 is low on space").closest("li");
    expect(muted).toHaveTextContent("Muted");
    expect(screen.getByText("1 osds down").closest("li")).not.toHaveTextContent(
      "Muted",
    );
  });
});
