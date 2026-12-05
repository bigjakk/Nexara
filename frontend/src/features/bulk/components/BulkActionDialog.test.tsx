import { afterEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import { renderWithProviders } from "@/test/test-utils";
import { bodiesOf, listOf, stubApi } from "@/test/fetch-stub";
import { makeNode, makeVM } from "@/test/cluster.fixtures";
import { grantPermissions } from "@/test/permissions";
import { setupUser } from "@/test/user";
import { BulkActionDialog } from "./BulkActionDialog";

const NODES = "/api/v1/clusters/c1/nodes";
const VMS = "/api/v1/clusters/c1/vms";
const STOPALL = `/api/v1/clusters/c1/nodes/pve-01/stopall`;

afterEach(() => {
  vi.unstubAllGlobals();
  grantPermissions();
});

const CLUSTER_SHUTDOWN = "/api/v1/clusters/c1/bulk-action/guest/shutdown";

function renderDialog(
  clusterVersion = "9.2",
  nodeVersion = "pve-manager/9.2.1/abc",
  node: string | null = "pve-01",
) {
  stubApi(
    {
      [NODES]: listOf([makeNode({ id: "n1", name: "pve-01" })]),
      [VMS]: listOf([
        makeVM({ vmid: 101, name: "linux01", status: "running" }),
        makeVM({ vmid: 102, name: "linux02", status: "stopped" }),
        makeVM({ vmid: 200, name: "linux03", status: "running", type: "lxc" }),
        makeVM({
          vmid: 300,
          name: "linux04",
          status: "running",
          node_id: "n2",
        }),
      ]),
    },
    {
      [`POST ${STOPALL}`]: {
        status: "ok",
        upid: "UPID:pve-01:1:1:1:stopall::u@pam:",
      },
      [`POST ${CLUSTER_SHUTDOWN}`]: {
        status: "ok",
        upid: "UPID:pve-01:1:1:1:bulk-shutdown::u@pam:",
      },
    },
  );
  renderWithProviders(
    <BulkActionDialog
      clusterId="c1"
      clusterPveVersion={clusterVersion}
      node={node}
      nodePveVersion={nodeVersion}
      otherNodes={["pve-02"]}
      action="stopall"
      onClose={vi.fn()}
    />,
  );
}

describe("BulkActionDialog", () => {
  // One wiring test: the window's shutdown sends the running guests of this
  // node only, with its force-stop and timeout, as one call.
  it("Shutdown posts the selected guests with force_stop and timeout", async () => {
    grantPermissions("execute:vm", "execute:container");
    renderDialog();
    const user = setupUser();
    await user.type(await screen.findByLabelText("Timeout (s)"), "60");
    await user.click(
      await screen.findByRole("button", { name: "Shut down 2 guests" }),
    );
    await waitFor(() => {
      expect(bodiesOf("POST", STOPALL)).toEqual([
        { vms: [101, 200], force_stop: true, timeout: 60 },
      ]);
    });
  });

  // The datacenter's window lists every node's guests, always offers Parallel
  // jobs, and posts to the cluster route.
  it("without a node, Shutdown posts every node's guests to the cluster route", async () => {
    grantPermissions("execute:vm", "execute:container");
    renderDialog("9.1", "", null);
    const user = setupUser();
    await user.type(await screen.findByLabelText("Parallel jobs"), "2");
    await user.click(
      await screen.findByRole("button", { name: "Shut down 3 guests" }),
    );
    await waitFor(() => {
      expect(bodiesOf("POST", CLUSTER_SHUTDOWN)).toEqual([
        { vms: [101, 200, 300], max_workers: 2, force_stop: true },
      ]);
    });
  });

  it.each([
    ["a release before it", "9.1", "pve-manager/9.1.1/abc"],
    ["a node of unknown version", "9.2", ""],
  ])("offers no Parallel jobs for %s", async (_name, release, version) => {
    grantPermissions("execute:vm", "execute:container");
    renderDialog(release, version);
    await screen.findByRole("button", { name: "Shut down 2 guests" });
    expect(screen.queryByLabelText("Parallel jobs")).toBeNull();
  });
});
