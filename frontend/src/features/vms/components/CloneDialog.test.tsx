import { describe, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import { apiClient } from "@/lib/api-client";
import { renderWithProviders } from "@/test/test-utils";
import { setupUser } from "@/test/user";
import { CloneDialog } from "./CloneDialog";
import { CloneToTemplateDialog } from "./CloneToTemplateDialog";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

const storage = (name: string, content: string) => ({
  storage: name,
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
        storage("store02", "rootdir,images"),
        storage("store03", "rootdir"),
      ]);
    }
    return Promise.resolve([]);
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

  it("clones a stopped container's current state without a snapshot", async () => {
    serve();
    const user = setupUser();
    renderWithProviders(<CloneDialog {...props} kind="ct" status="stopped" />);

    expect(await screen.findByLabelText("Snapshot")).toHaveValue("");
    await user.click(screen.getByRole("button", { name: "Clone" }));
    await waitFor(() => {
      expect(apiClient.post).toHaveBeenCalled();
    });
    expect(vi.mocked(apiClient.post).mock.calls[0]?.[1]).not.toHaveProperty(
      "snapname",
    );
  });

  it("lists images storage for a VM", async () => {
    serve();
    renderWithProviders(<CloneDialog {...props} kind="vm" />);
    expect(
      await screen.findByRole("option", { name: "store01" }),
    ).toBeVisible();
    expect(
      screen.queryByRole("option", { name: "store03" }),
    ).not.toBeInTheDocument();
    expect(screen.queryByLabelText("Snapshot")).toBeNull();
  });
});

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
