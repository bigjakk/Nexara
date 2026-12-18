import { expect, it, vi } from "vitest";
import { fireEvent, screen } from "@testing-library/react";
import { apiClient } from "@/lib/api-client";
import { renderWithProviders } from "@/test/test-utils";
import { makeCluster, makeVM } from "@/test/cluster.fixtures";
import { grantPermissions } from "@/test/permissions";
import { setupUser } from "@/test/user";
import { useSidebarStore } from "@/stores/sidebar-store";
import { CreateResourceDialogs } from "./CreateResourceDialogs";
import { VMTree } from "./VMTree";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

// Filing a guest and every folder action take manage:vm_folder: a Viewer
// could drag a guest, its drop was taken, and the folder menus opened, each
// answering 403.
it.each([
  [["view:vm", "manage:vm_folder"], true],
  [["view:vm"], false],
])(
  "with %j files guests and manages folders: %s",
  async (permissions, taken) => {
    grantPermissions(...permissions);
    vi.mocked(apiClient.list).mockImplementation((path: unknown) =>
      Promise.resolve(
        String(path) === "/api/v1/clusters"
          ? [makeCluster()]
          : String(path) === "/api/v1/clusters/c1/vms"
            ? [makeVM({ name: "linux01" })]
            : [],
      ),
    );
    vi.mocked(apiClient.get).mockResolvedValue({
      folders: [
        { id: "f1", cluster_id: "c1", parent_id: null, name: "folder01" },
      ],
      memberships: [],
    });
    useSidebarStore.setState({
      expandedNodes: new Set(["vm-cluster:c1", "vm-folder-unassigned:c1"]),
    });
    renderWithProviders(<VMTree />);

    const toggle = await screen.findByRole("button", {
      name: /^(Expand|Collapse) Discovered$/,
    });
    // fireEvent answers false when the handler took the drop (preventDefault).
    const refused = fireEvent.dragOver(toggle.parentElement as HTMLElement, {
      dataTransfer: { types: ["application/x-nexara-vm"] },
    });
    expect(refused).toBe(!taken);
    const guest = (await screen.findByText(/linux01/)).closest("[draggable]");
    expect(guest?.getAttribute("draggable")).toBe(String(taken));

    // A folder's menu, then the cluster's (opening one closes the other).
    const offered = (name: string) =>
      screen.queryByRole("menuitem", { name }) !== null;
    fireEvent.contextMenu(screen.getByText("folder01"));
    expect([
      offered("New subfolder"),
      offered("Rename"),
      offered("Delete"),
    ]).toEqual([taken, taken, taken]);
    fireEvent.contextMenu(
      screen.getByRole("button", { name: "Collapse cluster test-cluster" }),
    );
    expect(offered("New folder")).toBe(taken);
  },
);

// A guest's page opens its cluster here too, whichever link led there: the
// Inventory table's vm/ct links used to open nothing.
it("opens the cluster of the open guest", async () => {
  grantPermissions("view:vm");
  vi.mocked(apiClient.list).mockImplementation((path: unknown) =>
    Promise.resolve(String(path) === "/api/v1/clusters" ? [makeCluster()] : []),
  );
  vi.mocked(apiClient.get).mockResolvedValue({ folders: [], memberships: [] });
  useSidebarStore.setState({ expandedNodes: new Set() });
  renderWithProviders(<VMTree />, {
    router: { initialEntries: ["/inventory/vm/c1/v1"] },
  });

  expect(
    await screen.findByRole("button", {
      name: "Collapse cluster test-cluster",
    }),
  ).toHaveAttribute("aria-expanded", "true");
});

// A folder's menu offered no way to make a guest in it. Create VM and Create CT
// there open the cluster's dialogs, which file the new guest into the folder;
// an import is not offered, as nothing would be left to file it.
it("creates a guest from a folder's menu, for that folder", async () => {
  grantPermissions(
    "view:vm",
    "manage:vm",
    "manage:container",
    "manage:vm_import",
    "manage:vm_folder",
  );
  vi.mocked(apiClient.list).mockImplementation((path: unknown) =>
    Promise.resolve(String(path) === "/api/v1/clusters" ? [makeCluster()] : []),
  );
  vi.mocked(apiClient.get).mockResolvedValue({
    folders: [
      { id: "f1", cluster_id: "c1", parent_id: null, name: "folder01" },
    ],
    memberships: [],
  });
  useSidebarStore.setState({ expandedNodes: new Set(["vm-cluster:c1"]) });
  const user = setupUser();
  renderWithProviders(
    <>
      <VMTree />
      <CreateResourceDialogs />
    </>,
  );

  const offered = (name: string) =>
    screen.queryByRole("menuitem", { name }) !== null;
  fireEvent.contextMenu(
    await screen.findByRole("button", {
      name: "Collapse cluster test-cluster",
    }),
  );
  expect(offered("Import VM")).toBe(true);
  fireEvent.contextMenu(await screen.findByText("folder01"));
  expect([offered("Create CT"), offered("Import VM")]).toEqual([true, false]);
  await user.click(screen.getByRole("menuitem", { name: "Create VM" }));
  expect(
    await screen.findByRole("dialog", { name: "Create virtual machine" }),
  ).toHaveAccessibleDescription(/, in folder01$/);
});
