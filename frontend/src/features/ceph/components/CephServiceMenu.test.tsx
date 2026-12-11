import { beforeEach, describe, expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";
import { renderWithProviders } from "@/test/test-utils";
import { setupUser } from "@/test/user";
import { grantPermissions } from "@/test/permissions";
import { apiClient, ApiClientError } from "@/lib/api-client";
import { API_HINT } from "../lib/ceph-safety";
import { ManagerList } from "./ManagerList";
import { MDSList } from "./MDSList";
import { MonitorList } from "./MonitorList";
import type { CephMDS, CephMgr, CephMon } from "../types/ceph";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

const CLUSTER = "cccccccc-0000-0000-0000-000000000005";
const base = {
  addr: "192.0.2.1:6800",
  host: "pve-01",
  service: true,
  direxists: true,
};
const mon: CephMon = {
  ...base,
  name: "pve-01",
  rank: 0,
  quorum: true,
  state: "running",
};
const mgr: CephMgr = { ...base, name: "pve-01", state: "active" };
const mds: CephMDS = {
  ...base,
  name: "pve-01",
  state: "up:active",
  standby_replay: false,
  rank: 0,
};

beforeEach(() => {
  vi.resetAllMocks();
  grantPermissions("view:ceph", "manage:ceph");
  vi.mocked(apiClient.post).mockResolvedValue({ status: "dispatched" });
});

// Each panel's row menu sends Restart to its own route, after a confirmation.
describe("the monitor, manager and metadata server panels", () => {
  it.each([
    [
      "monitors",
      "mon.pve-01",
      <MonitorList key="a" monitors={[mon]} clusterId={CLUSTER} />,
    ],
    [
      "managers",
      "mgr.pve-01",
      <ManagerList key="b" managers={[mgr]} clusterId={CLUSTER} />,
    ],
    [
      "mds",
      "mds.pve-01",
      <MDSList key="c" servers={[mds]} clusterId={CLUSTER} />,
    ],
  ])("restarts a daemon through /ceph/%s", async (segment, service, panel) => {
    const user = setupUser();
    renderWithProviders(panel);

    await user.click(
      screen.getByRole("button", { name: `Actions for ${service}` }),
    );
    await user.click(await screen.findByRole("menuitem", { name: "Restart" }));
    expect(apiClient.post).not.toHaveBeenCalled();
    await user.click(await screen.findByRole("button", { name: "Restart" }));

    expect(apiClient.post).toHaveBeenCalledWith(
      `/api/v1/clusters/${CLUSTER}/ceph/${segment}/pve-01/restart`,
      {},
    );
  });

  // Ceph's refusal of a stop is shown in its words, and only the ticked box sends the override.
  it("stops anyway only after Ceph's refusal and the operator's tick", async () => {
    vi.mocked(apiClient.post).mockRejectedValueOnce(
      new ApiClientError(409, {
        error: "ceph_not_ok_to_stop",
        message: `Ceph says it is not safe to stop mon.pve-01: the last monitor.${API_HINT}`,
      }),
    );
    const user = setupUser();
    renderWithProviders(<MonitorList monitors={[mon]} clusterId={CLUSTER} />);

    await user.click(
      screen.getByRole("button", { name: "Actions for mon.pve-01" }),
    );
    await user.click(await screen.findByRole("menuitem", { name: "Stop" }));
    await user.click(await screen.findByRole("button", { name: "Stop" }));

    expect(await screen.findByText(/the last monitor\./)).toBeVisible();
    const anyway = screen.getByRole("button", { name: "Stop anyway" });
    expect(anyway).toBeDisabled();
    await user.click(screen.getByRole("checkbox"));
    await user.click(anyway);

    expect(vi.mocked(apiClient.post).mock.calls[1]?.[1]).toEqual({
      override_ceph_safety: true,
    });
  });

  // After a refusal, an error from the override send is shown, and a 503 is headed as unanswered.
  it("shows a failure of the override send after a 503", async () => {
    vi.mocked(apiClient.post)
      .mockRejectedValueOnce(
        new ApiClientError(503, {
          error: "ceph_safety_unavailable",
          message: `Ceph could not be asked.${API_HINT}`,
        }),
      )
      .mockRejectedValueOnce(
        new ApiClientError(502, {
          error: "bad_gateway",
          message: "node unreachable",
        }),
      );
    const user = setupUser();
    renderWithProviders(<MonitorList monitors={[mon]} clusterId={CLUSTER} />);

    await user.click(
      screen.getByRole("button", { name: "Actions for mon.pve-01" }),
    );
    await user.click(await screen.findByRole("menuitem", { name: "Stop" }));
    await user.click(await screen.findByRole("button", { name: "Stop" }));
    expect(await screen.findByText("Ceph could not be asked")).toBeVisible();
    await user.click(screen.getByRole("checkbox"));
    await user.click(screen.getByRole("button", { name: "Stop anyway" }));

    expect(await screen.findByText("node unreachable")).toBeVisible();
  });

  // A daemon's syslog is a node journal, which needs manage:node (view:node is not enough).
  it.each([
    [["view:ceph", "view:node"], false],
    [["view:ceph", "manage:node"], true],
  ] as const)("syslog with %j: %s", async (perms, offered) => {
    grantPermissions(...perms);
    const user = setupUser();
    renderWithProviders(<ManagerList managers={[mgr]} clusterId={CLUSTER} />);
    if (!offered) {
      expect(
        screen.queryByRole("button", { name: /Actions for/ }),
      ).not.toBeInTheDocument();
      return;
    }
    await user.click(
      screen.getByRole("button", { name: "Actions for mgr.pve-01" }),
    );
    expect(
      await screen.findByRole("menuitem", { name: "Syslog" }),
    ).toBeVisible();
  });
});

// Create asks for a host (and a metadata server's id) and posts to the segment;
// Destroy confirms, then deletes; a monitor's refusal is sent again only with the override.
describe("creating and destroying a daemon", () => {
  beforeEach(() => {
    vi.mocked(apiClient.list).mockResolvedValue([
      { name: "pve-01", pve_version: "9.3.1" },
      { name: "pve-02", pve_version: "9.3.1" },
    ]);
    vi.mocked(apiClient.delete).mockResolvedValue({ status: "dispatched" });
  });

  it.each([
    ["monitors", { node: "pve-01" }, "monitors"],
    ["managers", { node: "pve-01" }, "managers"],
    ["mds", { node: "pve-01", name: "pve-01" }, "mds"],
  ] as const)(
    "creates one through POST /ceph/%s",
    async (kind, body, segment) => {
      const user = setupUser();
      renderWithProviders(
        kind === "monitors" ? (
          <MonitorList monitors={[]} clusterId={CLUSTER} />
        ) : kind === "managers" ? (
          <ManagerList managers={[]} clusterId={CLUSTER} />
        ) : (
          <MDSList servers={[]} clusterId={CLUSTER} />
        ),
      );

      await user.click(screen.getByRole("button", { name: "Create" }));
      await user.click(await screen.findByRole("button", { name: "Create" }));

      expect(apiClient.post).toHaveBeenCalledWith(
        `/api/v1/clusters/${CLUSTER}/ceph/${segment}`,
        body,
      );
    },
  );

  // An id already listed fails only inside Proxmox's task, so the dialog stops it first.
  it("flags a metadata server id that already exists and sends nothing", async () => {
    const user = setupUser();
    renderWithProviders(<MDSList servers={[mds]} clusterId={CLUSTER} />);

    await user.click(screen.getByRole("button", { name: "Create" }));

    expect(await screen.findByText(/already exists/)).toBeVisible();
    expect(
      (await screen.findAllByRole("button", { name: "Create" })).at(-1),
    ).toBeDisabled();
    expect(apiClient.post).not.toHaveBeenCalled();
  });

  it("destroys a monitor only after Ceph's refusal and the tick", async () => {
    vi.mocked(apiClient.delete)
      .mockRejectedValueOnce(
        new ApiClientError(409, {
          error: "ceph_not_ok_to_stop",
          message: `Ceph says it is not safe to destroy mon.pve-01: the last monitor.${API_HINT}`,
        }),
      )
      .mockResolvedValueOnce({ status: "dispatched" });
    const user = setupUser();
    renderWithProviders(<MonitorList monitors={[mon]} clusterId={CLUSTER} />);

    await user.click(
      screen.getByRole("button", { name: "Actions for mon.pve-01" }),
    );
    await user.click(await screen.findByRole("menuitem", { name: "Destroy" }));
    await user.click(await screen.findByRole("button", { name: "Destroy" }));
    await user.click(await screen.findByRole("checkbox"));
    await user.click(screen.getByRole("button", { name: "Destroy anyway" }));

    const paths = vi
      .mocked(apiClient.delete)
      .mock.calls.map((c) => String(c[0]));
    expect(paths[0]).toBe(`/api/v1/clusters/${CLUSTER}/ceph/monitors/pve-01`);
    expect(paths[1]).toBe(
      `/api/v1/clusters/${CLUSTER}/ceph/monitors/pve-01?override_ceph_safety=true`,
    );
  });
});
