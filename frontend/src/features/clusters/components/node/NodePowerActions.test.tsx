import { afterEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import { createTestQueryClient, renderWithProviders } from "@/test/test-utils";
import { stubApi } from "@/test/fetch-stub";
import { setupUser } from "@/test/user";
import { useAuthStore } from "@/stores/auth-store";
import { NodePowerActions } from "./NodePowerActions";

const CONFIGURED = "/api/v1/clusters/c1/ssh-credentials/configured";

afterEach(() => {
  vi.unstubAllGlobals();
  useAuthStore.setState({ user: null, permissions: [] });
});

function renderActions(
  client = createTestQueryClient(),
  clusterPveVersion = "",
  nodeVersions: string[] = [],
) {
  renderWithProviders(
    <NodePowerActions
      clusterId="c1"
      clusterPveVersion={clusterPveVersion}
      nodeVersions={nodeVersions}
      nodeName="pve-01"
      otherNodes={["pve-02"]}
      inMaintenance={false}
      canReport={false}
    />,
    { client },
  );
}

// Maintenance runs over SSH. Whether the cluster has a credential comes from
// the boolean route a built-in Operator may read, not from the credential read
// (left unstubbed here, so it fails as an Operator's 403 would).
describe("NodePowerActions", () => {
  it("offers maintenance when the cluster says it has SSH credentials", async () => {
    useAuthStore.setState({ user: null, permissions: ["manage:node"] });
    stubApi({ [CONFIGURED]: { configured: true } });
    renderActions();

    expect(
      await screen.findByRole("button", { name: "Enter maintenance" }),
    ).toBeInTheDocument();
  });

  // Proxmox VE 9.3 takes maintenance through its API (useNodeMaintenanceAccess):
  // no SSH credential is needed or asked about, and the dialog names none.
  it("offers maintenance on 9.3 with no SSH credential, and says no SSH", async () => {
    useAuthStore.setState({ user: null, permissions: ["manage:node"] });
    const api = stubApi({ [CONFIGURED]: { configured: false } });
    renderActions(createTestQueryClient(), "9.3");

    await setupUser().click(
      await screen.findByRole("button", { name: "Enter maintenance" }),
    );
    expect(screen.getByRole("alertdialog")).not.toHaveTextContent("SSH");
    expect(api.sent).not.toContain(`GET ${CONFIGURED}`);
  });

  // A Viewer's check could only 403, which reads as "could not check": it is
  // not sent, and maintenance, which takes manage:node, is not offered at all.
  it("offers no maintenance, and asks nothing, without manage:node", () => {
    stubApi({ [CONFIGURED]: { configured: true } });
    const client = createTestQueryClient();
    renderActions(client);

    expect(screen.queryByRole("button", { name: /maintenance/i })).toBeNull();
    // Read once mounted: a sent check is in flight by now, a disabled one idle.
    expect(client.isFetching({ queryKey: ["ssh-credentials", "c1"] })).toBe(0);
  });

  // Every item of More actions takes manage:node: without it there is no menu.
  it.each([
    { granted: [] as string[], items: [] as string[] },
    { granted: ["manage:node"], items: ["Evacuate", "Reboot", "Shutdown"] },
  ])("More actions with $granted offers $items", async ({ granted, items }) => {
    useAuthStore.setState({ user: null, permissions: granted });
    stubApi({ [CONFIGURED]: { configured: true } });
    renderActions();

    const menu = screen.queryByRole("button", { name: "More actions" });
    if (menu !== null) await setupUser().click(menu);
    await waitFor(() => {
      expect(
        screen.queryAllByRole("menuitem").map((item) => item.textContent),
      ).toEqual(items);
    });
  });

  // Bulk actions: Suspend takes a VM (execute:vm) and a node from 8.0.8; Migrate
  // needs another node (renderActions gives one); the menu needs manage:node and
  // an execute grant.
  it.each([
    { granted: ["manage:node"], items: null },
    {
      granted: ["manage:node", "execute:container"],
      items: ["Bulk start", "Bulk shutdown", "Bulk migrate"],
    },
    {
      granted: ["manage:node", "execute:vm"],
      items: ["Bulk start", "Bulk shutdown", "Bulk suspend", "Bulk migrate"],
    },
  ])("Bulk actions with $granted offers $items", async ({ granted, items }) => {
    useAuthStore.setState({ user: null, permissions: granted });
    stubApi({ [CONFIGURED]: { configured: true } });
    renderActions();

    const menu = screen.queryByRole("button", { name: "Bulk actions" });
    if (items === null) {
      expect(menu).toBeNull();
      return;
    }
    await setupUser().click(menu as HTMLElement);
    await waitFor(() => {
      expect(
        screen.queryAllByRole("menuitem").map((item) => item.textContent),
      ).toEqual(items);
    });
  });

  // With no SSH credential, only a role that may set one (manage:ssh_credentials)
  // is told how to.
  it.each([
    [
      ["manage:node"],
      "Node maintenance needs SSH credentials for this cluster. Use Evacuate instead.",
    ],
    [
      ["manage:node", "manage:ssh_credentials"],
      "Configure SSH credentials (Security → Rolling updates → SSH access) to use node maintenance, or use Evacuate.",
    ],
  ])(
    "with %j and no SSH credential, Maintenance says %j",
    async (permissions, title) => {
      useAuthStore.setState({ user: null, permissions });
      stubApi({ [CONFIGURED]: { configured: false } });
      renderActions();

      expect(
        await screen.findByRole("button", { name: "Maintenance" }),
      ).toHaveAttribute("title", title);
    },
  );

  // The call has no proxyto: a 9.2 cluster with a node below 9.2.33 keeps the SSH
  // check, so with no credential Maintenance stays disabled with its hint.
  it("keeps the SSH check on a 9.2 cluster with a 9.2.32 node", async () => {
    useAuthStore.setState({ user: null, permissions: ["manage:node"] });
    const api = stubApi({ [CONFIGURED]: { configured: false } });
    renderActions(createTestQueryClient(), "9.2", [
      "pve-manager/9.2.32/0123abcd",
    ]);

    expect(
      await screen.findByRole("button", { name: "Maintenance" }),
    ).toBeDisabled();
    expect(api.sent).toContain(`GET ${CONFIGURED}`);
  });

  // "Allow local disk migration" is ticked by default, as in Proxmox's bulk
  // migrate, and the evacuate sends what it says.
  it("sends with_local_disks as Allow local disk migration says", async () => {
    const EVACUATE = "POST /api/v1/clusters/c1/nodes/pve-01/evacuate";
    useAuthStore.setState({ user: null, permissions: ["manage:node"] });
    stubApi(
      { [CONFIGURED]: { configured: true } },
      { [EVACUATE]: { status: "ok", migrations: [] } },
    );
    renderActions();
    const user = setupUser();
    await user.click(
      await screen.findByRole("button", { name: "More actions" }),
    );
    await user.click(await screen.findByRole("menuitem", { name: "Evacuate" }));
    const box = await screen.findByRole("checkbox", {
      name: "Allow local disk migration",
    });
    expect(box).toBeChecked();
    await user.click(box);
    await user.click(screen.getByRole("button", { name: "Evacuate" }));

    await waitFor(() => {
      const call = vi
        .mocked(fetch)
        .mock.calls.find(([, init]) => init?.method === "POST");
      const body = call?.[1]?.body;
      expect(typeof body === "string" ? JSON.parse(body) : body).toEqual({
        with_local_disks: false,
      });
    });
  });
});
