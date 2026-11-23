import { expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { apiClient } from "@/lib/api-client";
import { renderWithProviders } from "@/test/test-utils";
import { grantPermissions } from "@/test/permissions";
import { CloudInitPanel } from "./CloudInitPanel";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

// A Viewer got the fields and Save, which the config route refuses.
it.each([
  [["manage:vm"], false],
  [["view:vm"], true],
])(
  "with %j shows the cloud-init settings read-only: %s",
  async (permissions, readOnly) => {
    grantPermissions(...permissions);
    vi.mocked(apiClient.get).mockResolvedValue({
      ide2: "store01:vm-101-cloudinit,media=cdrom",
      ciuser: "ubuntu",
    });
    renderWithProviders(<CloudInitPanel clusterId="c1" vmId="vm-1" />);

    expect(await screen.findByDisplayValue("ubuntu")).toHaveProperty(
      "disabled",
      readOnly,
    );
    expect(screen.queryByRole("button", { name: "Save" }) === null).toBe(
      readOnly,
    );
  },
);

// Proxmox hands the keys back urlencoded and takes them urlencoded; sending
// the decoded text made every save on a VM that has keys fail.
it("saves with the stored keys urlencoded, and removes them once emptied", async () => {
  grantPermissions("manage:vm");
  vi.mocked(apiClient.get).mockResolvedValue({
    ide2: "store01:vm-101-cloudinit,media=cdrom",
    ciuser: "ubuntu",
    sshkeys: "ssh-ed25519%20AAAA%20user%40example.com",
  });
  vi.mocked(apiClient.put).mockResolvedValue({ status: "ok" });
  renderWithProviders(<CloudInitPanel clusterId="c1" vmId="vm-1" />);

  const user = userEvent.setup();
  await user.type(await screen.findByDisplayValue("ubuntu"), "2");
  await user.click(screen.getByRole("button", { name: "Save" }));
  await waitFor(() => {
    expect(apiClient.put).toHaveBeenLastCalledWith(expect.any(String), {
      fields: {
        ciuser: "ubuntu2",
        sshkeys: "ssh-ed25519%20AAAA%20user%40example.com",
      },
    });
  });

  await user.clear(screen.getByDisplayValue(/^ssh-ed25519 AAAA/));
  await user.click(screen.getByRole("button", { name: "Save" }));
  await waitFor(() => {
    expect(apiClient.put).toHaveBeenLastCalledWith(expect.any(String), {
      fields: { ciuser: "ubuntu2", delete: "sshkeys" },
    });
  });
});

// A stored value that does not decode (stray %) went back double-encoded.
it("sends an undecodable stored key as stored", async () => {
  grantPermissions("manage:vm");
  vi.mocked(apiClient.get).mockResolvedValue({
    ide2: "store01:vm-101-cloudinit,media=cdrom",
    ciuser: "ubuntu",
    sshkeys: "ssh-ed25519%20AAAA%20100%",
  });
  vi.mocked(apiClient.put).mockResolvedValue({ status: "ok" });
  renderWithProviders(<CloudInitPanel clusterId="c1" vmId="vm-1" />);

  const user = userEvent.setup();
  await user.type(await screen.findByDisplayValue("ubuntu"), "2");
  await user.click(screen.getByRole("button", { name: "Save" }));
  await waitFor(() => {
    expect(apiClient.put).toHaveBeenLastCalledWith(expect.any(String), {
      fields: { ciuser: "ubuntu2", sshkeys: "ssh-ed25519%20AAAA%20100%" },
    });
  });
});
