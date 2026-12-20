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

const cap = vi.hoisted(() => ({ max: 1000 }));
vi.mock("../lib/bulk-filters", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../lib/bulk-filters")>()),
  get BULK_MAX_GUESTS() {
    return cap.max;
  },
}));

afterEach(() => {
  vi.unstubAllGlobals();
  grantPermissions();
  cap.max = 1000;
});

const CLUSTER_SHUTDOWN = "/api/v1/clusters/c1/bulk-action/guest/shutdown";
const CLUSTER_MIGRATE = "/api/v1/clusters/c1/bulk-action/guest/migrate";

function renderDialog(
  clusterVersion = "9.2",
  nodeVersion = "pve-manager/9.2.1/abc",
  node: string | null = "pve-01",
  action: "startall" | "stopall" | "migrateall" = "stopall",
) {
  stubApi(
    {
      [NODES]: listOf([makeNode({ id: "n1", name: "pve-01" })]),
      [VMS]: listOf([
        makeVM({ vmid: 101, name: "linux01", status: "running" }),
        makeVM({ vmid: 102, name: "linux02", status: "stopped" }),
        makeVM({ vmid: 200, name: "linux03", status: "running", type: "lxc" }),
        makeVM({
          vmid: 201,
          name: "linux05",
          status: "suspended",
          type: "lxc",
        }),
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
      [`POST ${CLUSTER_MIGRATE}`]: {
        status: "ok",
        upid: "UPID:pve-01:1:1:1:bulk-migrate::u@pam:",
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
      action={action}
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

  // The datacenter's migrate falls back to Proxmox's own count, so it sends none
  // unless one is typed: a count is refused while a 9.1.2 node sits beside an
  // older one.
  it("without a node, Migrate sends no Parallel jobs unless one is typed", async () => {
    grantPermissions("execute:vm", "execute:container");
    renderDialog("9.2", "", null, "migrateall");
    const user = setupUser();
    await user.selectOptions(
      await screen.findByLabelText("Target node"),
      "pve-02",
    );
    await user.click(
      screen.getByRole("button", { name: /^Migrate \d+ guests$/ }),
    );
    await waitFor(() => {
      expect(bodiesOf("POST", CLUSTER_MIGRATE)).toHaveLength(1);
    });
    expect(bodiesOf("POST", CLUSTER_MIGRATE)[0]).not.toHaveProperty(
      "max_workers",
    );
  });

  // Proxmox's bulk start boots a suspended container afresh, so the window
  // warns once its filters select one.
  it("warns that Start boots a selected suspended container afresh", async () => {
    grantPermissions("execute:vm", "execute:container");
    renderDialog("9.2", "pve-manager/9.2.1/abc", "pve-01", "startall");
    const warning = /Suspended containers boot afresh/;
    await screen.findByRole("button", { name: "Start 1 guest" });
    expect(screen.queryByText(warning)).toBeNull();
    await setupUser().selectOptions(screen.getByLabelText("Status"), "");
    expect(await screen.findByText(warning)).toBeInTheDocument();
  });

  // The API takes at most BULK_MAX_GUESTS in vms (lowered here): a larger
  // selection holds the button with a hint, rather than sending a list the
  // server refuses.
  it("holds a selection over the guests the API takes", async () => {
    grantPermissions("execute:vm", "execute:container");
    cap.max = 1;
    renderDialog();
    expect(
      await screen.findByText(/At most 1 guests at once/),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: "Shut down 2 guests" }),
    ).toBeDisabled();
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
