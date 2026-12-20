import { describe, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import { apiClient } from "@/lib/api-client";
import { renderWithProviders } from "@/test/test-utils";
import { fill, setupUser } from "@/test/user";
import { CloneDialog } from "./CloneDialog";
import { CloneToTemplateDialog } from "./CloneToTemplateDialog";
import { DeployTemplateDialog } from "./DeployTemplateDialog";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

const storage = (name: string, content: string, type = "dir") => ({
  storage: name,
  type,
  content,
  active: true,
  enabled: true,
});

function serve() {
  vi.clearAllMocks();
  vi.mocked(apiClient.get).mockResolvedValue({ vmid: 200 });
  vi.mocked(apiClient.post).mockResolvedValue({ upid: "", status: "OK" });
  vi.mocked(apiClient.list).mockImplementation((path) => {
    const p = String(path);
    if (p.endsWith("/snapshots")) {
      return Promise.resolve([
        { name: "snap2", snap_time: 200 },
        { name: "snap1", snap_time: 100 },
      ]);
    }
    if (p.endsWith("/storage")) {
      return Promise.resolve([
        storage("store01", "images"),
        storage("store02", "rootdir,images", "lvmthin"),
        storage("store03", "rootdir"),
      ]);
    }
    if (p.endsWith("/pools")) return Promise.resolve([{ poolid: "pool01" }]);
    if (p.endsWith("/nodes")) {
      return Promise.resolve([
        { id: "node-01", name: "pve-01" },
        { id: "node-02", name: "pve-02" },
      ]);
    }
    return Promise.resolve([]);
  });
}

/** GET answers, the feature check's by its feature (Qemu.pm vm_feature's nodes). */
function answerFeature(nodes: Record<string, string[]>, guest: object) {
  vi.mocked(apiClient.get).mockImplementation((path) => {
    const feature = /\/feature\?feature=(\w+)/.exec(String(path))?.[1];
    return Promise.resolve(
      feature === undefined
        ? guest
        : { has_feature: true, nodes: nodes[feature] },
    );
  });
}

const props = {
  open: true,
  onOpenChange: () => undefined,
  clusterId: "cluster01",
  resourceId: "guest-01",
  sourceName: "linux01",
};

describe("CloneDialog for a container", () => {
  // Proxmox clones a running container only from a snapshot, and a container
  // keeps its disks on rootdir storage, not images.
  it("clones a running container from its newest snapshot, onto a rootdir storage", async () => {
    serve();
    const user = setupUser();
    renderWithProviders(<CloneDialog {...props} kind="ct" status="running" />);

    const select = await screen.findByLabelText("Snapshot");
    await waitFor(() => {
      expect(select).toHaveValue("snap2");
    });
    expect(screen.queryByRole("option", { name: "current" })).toBeNull();
    expect(
      screen.queryByRole("option", { name: "store01" }),
    ).not.toBeInTheDocument();
    expect(screen.getByRole("option", { name: "store03" })).toBeVisible();

    await user.click(screen.getByRole("button", { name: "Clone" }));
    await waitFor(() => {
      expect(apiClient.post).toHaveBeenCalledWith(
        "/api/v1/clusters/cluster01/containers/guest-01/clone",
        expect.objectContaining({ snapname: "snap2", full: true }),
      );
    });
  });

  // A suspended container is stopped, its checkpoint on disk.
  it.each(["stopped", "suspended"])(
    "clones a %s container's current state without a snapshot",
    async (status) => {
      serve();
      const user = setupUser();
      renderWithProviders(<CloneDialog {...props} kind="ct" status={status} />);

      expect(await screen.findByLabelText("Snapshot")).toHaveValue("");
      await user.click(screen.getByRole("button", { name: "Clone" }));
      await waitFor(() => {
        expect(apiClient.post).toHaveBeenCalled();
      });
      expect(vi.mocked(apiClient.post).mock.calls[0]?.[1]).not.toHaveProperty(
        "snapname",
      );
    },
  );

  it("lists images storage for a VM", async () => {
    serve();
    renderWithProviders(<CloneDialog {...props} kind="vm" />);
    expect(
      await screen.findByRole("option", { name: "store01" }),
    ).toBeVisible();
    expect(
      screen.queryByRole("option", { name: "store03" }),
    ).not.toBeInTheDocument();
  });
});

// Proxmox's Clone window: a VM, too, clones from a snapshot, and a full clone
// onto a file store is offered its format, qcow2 first.
it("clones a VM from a snapshot into a pool, in a file store's format", async () => {
  serve();
  const user = setupUser();
  renderWithProviders(<CloneDialog {...props} kind="vm" />);
  await screen.findByRole("option", { name: "snap1" });
  fill(screen.getByLabelText("Snapshot"), "snap1");
  await screen.findByRole("option", { name: "pool01" });
  fill(screen.getByLabelText("Resource pool"), "pool01");
  fill(screen.getByLabelText("Target storage"), "store01");
  expect(screen.getByLabelText("Format")).toHaveValue("qcow2");

  await user.click(screen.getByRole("button", { name: "Clone" }));
  await waitFor(() => {
    expect(apiClient.post).toHaveBeenCalledWith(
      "/api/v1/clusters/cluster01/vms/guest-01/clone",
      expect.objectContaining({
        full: true,
        storage: "store01",
        format: "qcow2",
        snapname: "snap1",
        pool: "pool01",
      }),
    );
  });
});

// A template clones linked by default, as in Proxmox; Full was ticked, and
// Deploy sent its storage with Full unticked, which Proxmox refuses.
it.each([
  ["Clone", "Clone", () => <CloneDialog {...props} kind="vm" />],
  [
    "Deploy",
    "Deploy",
    () => (
      <DeployTemplateDialog
        open
        onOpenChange={() => undefined}
        clusterId="cluster01"
        vmId="guest-01"
        kind="vm"
        templateName="linux01"
      />
    ),
  ],
])(
  "%s of a template is linked and sends neither full nor storage",
  async (_name, button, dialog) => {
    serve();
    vi.mocked(apiClient.get).mockResolvedValue({ vmid: 200, template: true });
    const user = setupUser();
    renderWithProviders(dialog());
    expect(await screen.findByLabelText("Mode")).toHaveValue("linked");
    expect(screen.queryByLabelText("Target storage")).toBeNull();
    await waitFor(() => {
      expect(screen.getByLabelText("New VMID")).toHaveValue(200);
    });

    await user.click(screen.getByRole("button", { name: button }));
    await waitFor(() => {
      expect(apiClient.post).toHaveBeenCalled();
    });
    const body = vi.mocked(apiClient.post).mock.calls[0]?.[1];
    expect(body).not.toHaveProperty("full");
    expect(body).not.toHaveProperty("storage");
  },
);

// Clone to template posts to the same Proxmox clone, so it picks the same way.
it("clone to template of a running container sends the newest snapshot", async () => {
  serve();
  const user = setupUser();
  renderWithProviders(
    <CloneToTemplateDialog {...props} kind="ct" status="running" />,
  );
  await waitFor(() => {
    expect(screen.getByLabelText("Snapshot")).toHaveValue("snap2");
  });
  expect(screen.queryByRole("option", { name: "store01" })).toBeNull();
  await user.click(screen.getByRole("button", { name: "Clone to template" }));
  await waitFor(() => {
    expect(apiClient.post).toHaveBeenCalledWith(
      "/api/v1/clusters/cluster01/containers/guest-01/clone-to-template",
      expect.objectContaining({ snapname: "snap2" }),
    );
  });
});

// Proxmox's Clone window asks its feature check where the clone may go, for the
// snapshot picked, and refuses the other nodes (window/Clone.js verifyFeature).
it("offers only the nodes Proxmox allows the clone on", async () => {
  serve();
  answerFeature({ copy: ["pve-01"] }, { vmid: 200 });
  renderWithProviders(<CloneDialog {...props} kind="ct" status="running" />);
  await waitFor(() => {
    expect(screen.getByRole("option", { name: "pve-02" })).toBeDisabled();
  });
  expect(screen.getByRole("option", { name: "pve-01" })).toBeEnabled();
  expect(apiClient.get).toHaveBeenCalledWith(
    "/api/v1/clusters/cluster01/containers/guest-01/feature?feature=copy&snapname=snap2",
  );
});

// A node picked for a linked clone that a full one may not go to: Proxmox
// refuses that clone, so the dialog says so and holds Clone.
it("refuses a picked node the clone's new mode does not allow", async () => {
  serve();
  answerFeature(
    { clone: ["pve-01", "pve-02"], copy: ["pve-01"] },
    { vmid: 200, template: true },
  );
  renderWithProviders(<CloneDialog {...props} kind="vm" />);
  await waitFor(() => {
    expect(screen.getByRole("option", { name: "pve-02" })).toBeEnabled();
  });
  fill(screen.getByLabelText("Target node"), "pve-02");
  fill(screen.getByLabelText("Mode"), "full");
  expect(
    await screen.findByText("Proxmox does not allow this clone on this node."),
  ).toBeVisible();
  expect(screen.getByRole("button", { name: "Clone" })).toBeDisabled();
});

// Clone to template and Deploy take the same node check: a node Proxmox refuses
// is not offered, and one picked before Mode changed holds the dialog's button.
it.each([
  ["Clone to template", () => <CloneToTemplateDialog {...props} kind="vm" />],
  [
    "Deploy",
    () => (
      <DeployTemplateDialog
        open
        onOpenChange={() => undefined}
        clusterId="cluster01"
        vmId="guest-01"
        kind="vm"
        templateName="linux01"
      />
    ),
  ],
])(
  "%s offers only the nodes Proxmox allows the clone on",
  async (button, dialog) => {
    serve();
    answerFeature(
      { clone: ["pve-01", "pve-02"], copy: ["pve-01"] },
      { vmid: 200, template: true },
    );
    renderWithProviders(dialog());
    await waitFor(() => {
      expect(screen.getByRole("option", { name: "pve-02" })).toBeEnabled();
    });
    fill(screen.getByLabelText("Target node"), "pve-02");
    fill(screen.getByLabelText("Mode"), "full");
    expect(
      await screen.findByText(
        "Proxmox does not allow this clone on this node.",
      ),
    ).toBeVisible();
    expect(screen.getByRole("option", { name: "pve-02" })).toBeDisabled();
    expect(screen.getByRole("button", { name: button })).toBeDisabled();
  },
);
