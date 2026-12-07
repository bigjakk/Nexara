import { beforeEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import { renderWithProviders } from "@/test/test-utils";
import { grantPermissions } from "@/test/permissions";
import { setupUser } from "@/test/user";
import { apiClient } from "@/lib/api-client";

import { CephStatusPanel } from "./CephStatusPanel";
import type { CephPGStateCount, CephStatus } from "../types/ceph";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);
vi.mock("sonner", async () => (await import("@/test/mocks")).sonnerMock());

beforeEach(() => {
  vi.clearAllMocks();
  vi.mocked(apiClient.list).mockResolvedValue([]);
  vi.mocked(apiClient.put).mockResolvedValue({});
});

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
    quorum_names: [],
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
    renderWithProviders(
      <CephStatusPanel status={status(pgs)} clusterId="c1" />,
    );
    expect(screen.getByText("97")).toBeInTheDocument();
    expect(screen.getByText(want)).toBeInTheDocument();
  });
});

// 12.10: Ceph leaves a muted check out of its status, and Proxmox's Status
// panel fades it: it is listed as Muted and not counted as raised.
describe("a muted health check", () => {
  it("reads Muted and is not counted as raised", () => {
    renderWithProviders(
      <CephStatusPanel
        clusterId="c1"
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

// 12.20: Mute sends the typed or picked duration; Unmute asks first and sends
// value=false alone; a cluster with a node older than 9.2.12 offers neither.
describe("muting a health check", () => {
  const checks = {
    status: "HEALTH_WARN",
    checks: [
      {
        type: "OSDMAP_FLAGS",
        severity: "HEALTH_WARN",
        message: "noout flag(s) set",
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
  };
  const panel = () => (
    <CephStatusPanel
      clusterId="c1"
      status={status([{ state_name: "active+clean", count: 97 }], checks)}
    />
  );
  const nodes = (v: string) => [{ pve_version: `pve-manager/${v}/abc` }];

  it("sends the duration, and confirms before unmuting", async () => {
    grantPermissions("manage:ceph");
    vi.mocked(apiClient.list).mockResolvedValue(nodes("9.2.12"));
    const user = setupUser();
    renderWithProviders(panel());

    await user.click(
      await screen.findByRole("button", { name: "Mute OSDMAP_FLAGS" }),
    );
    await user.click(screen.getByRole("button", { name: "1 hour" }));
    await user.click(screen.getByRole("button", { name: "Mute" }));
    await waitFor(() => {
      expect(apiClient.put).toHaveBeenCalledWith(
        "/api/v1/clusters/c1/ceph/health-mute/OSDMAP_FLAGS",
        { value: true, ttl: "1h" },
      );
    });

    await user.click(
      screen.getByRole("button", { name: "Unmute MON_DISK_LOW" }),
    );
    expect(apiClient.put).toHaveBeenCalledTimes(1);
    await user.click(screen.getByRole("button", { name: "Unmute" }));
    await waitFor(() => {
      expect(apiClient.put).toHaveBeenLastCalledWith(
        "/api/v1/clusters/c1/ceph/health-mute/MON_DISK_LOW",
        { value: false },
      );
    });
  });

  it.each([
    {
      name: "a node older than 9.2.12",
      version: "9.2.11",
      perm: "manage:ceph",
    },
    {
      name: "a caller without manage:ceph",
      version: "9.2.12",
      perm: "view:ceph",
    },
  ])("offers neither with $name", async ({ version, perm }) => {
    grantPermissions(perm);
    vi.mocked(apiClient.list).mockResolvedValue(nodes(version));
    const { queryClient } = renderWithProviders(panel());
    await waitFor(() => {
      expect(
        queryClient.getQueryData(["clusters", "c1", "nodes"]),
      ).toBeDefined();
    });
    expect(screen.queryByRole("button", { name: /^Mute / })).toBeNull();
  });
});
