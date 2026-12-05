import { expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import userEvent, { type UserEvent } from "@testing-library/user-event";
import { apiClient, ApiClientError } from "@/lib/api-client";
import { renderWithProviders } from "@/test/test-utils";
import { grantPermissions } from "@/test/permissions";
import { CloudInitPanel } from "./CloudInitPanel";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

const CONFIG_URL = "/api/v1/clusters/c1/vms/vm-1/config";
const DIGEST = "aabbccddeeff00112233445566778899aabbccdd";

/** A VM with a cloud-init drive and two NICs, as GET …/config answers it. */
function vmConfig(extra: Record<string, unknown> = {}) {
  return {
    digest: DIGEST,
    ide2: "store01:vm-101-cloudinit,media=cdrom",
    net0: "virtio=02:00:00:00:00:01,bridge=vmbr0",
    net1: "virtio=02:00:00:00:00:02,bridge=vmbr0",
    ciuser: "ubuntu",
    ...extra,
  };
}

/** The config GET answers `config`; the cluster's (its version) `cluster`. */
function serve(config: Record<string, unknown>, cluster?: object) {
  vi.mocked(apiClient.list).mockResolvedValue([]);
  vi.mocked(apiClient.get).mockImplementation((path: string) => {
    if (path === CONFIG_URL) return Promise.resolve({ ...config });
    if (cluster && path === "/api/v1/clusters/c1")
      return Promise.resolve(cluster);
    return Promise.reject(new Error(`unexpected GET ${path}`));
  });
}

function renderPanel() {
  renderWithProviders(<CloudInitPanel clusterId="c1" vmId="vm-1" />);
  return userEvent.setup();
}

// A Viewer got the fields and Save, which the config route refuses.
it.each([
  [["manage:vm"], false],
  [["view:vm"], true],
])(
  "with %j shows the cloud-init settings read-only: %s",
  async (permissions, readOnly) => {
    grantPermissions(...permissions);
    serve(vmConfig());
    renderPanel();

    expect(await screen.findByDisplayValue("ubuntu")).toHaveProperty(
      "disabled",
      readOnly,
    );
    expect(screen.queryByRole("button", { name: "Save" }) === null).toBe(
      readOnly,
    );
  },
);

// An emptied field was not sent, so nothing could be cleared; only net0 had an
// IP config and ciupgrade no control. Save sends what moved, with the digest
// of the read the tab opened with. Proxmox takes the keys urlencoded (09.6).
it.each<
  [string, Record<string, unknown>, (user: UserEvent) => Promise<void>, object]
>([
  [
    "a cleared user is deleted",
    {},
    (user) => user.clear(screen.getByLabelText("User")),
    { delete: "ciuser" },
  ],
  [
    "net1's IP config is ipconfig1",
    {},
    (user) => user.type(screen.getByLabelText("IP config (net1)"), "ip=dhcp"),
    { ipconfig1: "ip=dhcp" },
  ],
  [
    "Upgrade packages turned off is ciupgrade 0",
    {},
    (user) =>
      user.click(screen.getByRole("switch", { name: "Upgrade packages" })),
    { ciupgrade: "0" },
  ],
  [
    "Upgrade packages turned on again is deleted",
    { ciupgrade: 0 },
    (user) =>
      user.click(screen.getByRole("switch", { name: "Upgrade packages" })),
    { delete: "ciupgrade" },
  ],
  [
    "Remove password deletes the one set",
    { cipassword: "**********" },
    (user) =>
      user.click(screen.getByRole("button", { name: "Remove password" })),
    { delete: "cipassword" },
  ],
  [
    "DNS servers go space-separated, as cloud-init reads them",
    {},
    (user) =>
      user.type(screen.getByLabelText("DNS servers"), "192.0.2.53, 192.0.2.54"),
    { nameserver: "192.0.2.53 192.0.2.54" },
  ],
  [
    "edited keys go urlencoded",
    { sshkeys: "ssh-ed25519%20AAAA%20user%40example.com" },
    (user) => user.type(screen.getByLabelText("SSH public keys"), "2"),
    { sshkeys: "ssh-ed25519%20AAAA%20user%40example.com2" },
  ],
  [
    "emptied keys are deleted",
    { sshkeys: "ssh-ed25519%20AAAA%20user%40example.com" },
    (user) => user.clear(screen.getByLabelText("SSH public keys")),
    { delete: "sshkeys" },
  ],
  [
    // A stored value that does not decode (stray %) went back double-encoded.
    "keys that do not decode are not sent back unedited",
    { sshkeys: "ssh-ed25519%20AAAA%20100%" },
    (user) => user.type(screen.getByLabelText("User"), "2"),
    { ciuser: "ubuntu2" },
  ],
])("%s", async (_name, stored, edit, sent) => {
  grantPermissions("manage:vm");
  serve(vmConfig(stored));
  vi.mocked(apiClient.put).mockResolvedValue({ status: "ok" });
  const user = renderPanel();

  await screen.findByDisplayValue("ubuntu");
  await edit(user);
  await user.click(screen.getByRole("button", { name: "Save" }));
  await waitFor(() => {
    expect(apiClient.put).toHaveBeenCalledWith(CONFIG_URL, {
      fields: { ...sent, digest: DIGEST },
    });
  });
});

// Proxmox refuses a save whose digest is no longer the config's; the tab says
// so, and Reload starts the fields over from the config as it is now.
it("offers Reload when Proxmox refuses a stale digest", async () => {
  grantPermissions("manage:vm");
  serve(vmConfig());
  vi.mocked(apiClient.put).mockRejectedValue(
    new ApiClientError(409, {
      error: "conflict",
      message: "checksum mismatch (file change by other user?)",
    }),
  );
  const user = renderPanel();

  await user.type(await screen.findByDisplayValue("ubuntu"), "2");
  await user.click(screen.getByRole("button", { name: "Save" }));
  expect(await screen.findByText(/Reload and save again/)).toBeInTheDocument();

  serve(vmConfig({ ciuser: "admin" }));
  await user.click(screen.getByRole("button", { name: "Reload" }));
  expect(await screen.findByDisplayValue("admin")).toBeInTheDocument();
});

// A token may set ciupgrade from 8.1 (qemu-server 8.0.7); an older cluster
// would refuse the save, so it is not offered there.
it.each([
  ["8.0", false],
  ["8.1", true],
])("on Proxmox VE %s offers Upgrade packages: %s", async (release, offered) => {
  grantPermissions("manage:vm");
  serve(vmConfig(), { id: "c1", pve_version: release });
  renderPanel();

  await screen.findByDisplayValue("ubuntu");
  await waitFor(() => {
    expect(
      screen.queryByRole("switch", { name: "Upgrade packages" }) !== null,
    ).toBe(offered);
  });
});

// A key changed since the image was made is marked, with the image's value on
// hover; Regenerate image sends the PUT.
it("marks a key not in the image yet and regenerates it", async () => {
  grantPermissions("manage:vm");
  serve(vmConfig({ ciuser: "bob" }));
  vi.mocked(apiClient.list).mockResolvedValue([
    { key: "ciuser", value: "ubuntu", pending: "bob" },
  ]);
  vi.mocked(apiClient.put).mockResolvedValue({ status: "ok" });
  const user = renderPanel();

  const mark = await screen.findByText("Not in the image yet");
  expect(mark).toHaveAttribute("title", "The image has: ubuntu");
  await user.click(screen.getByRole("button", { name: "Regenerate image" }));
  await waitFor(() => {
    expect(apiClient.put).toHaveBeenCalledWith(
      "/api/v1/clusters/c1/vms/vm-1/cloudinit",
      {},
    );
  });
});

// Regenerate builds from the saved config: it waits while edits are unsaved,
// and rereads the config after, whose digest Proxmox moved.
it("disables Regenerate for unsaved edits and rereads the config after", async () => {
  grantPermissions("manage:vm");
  serve(vmConfig());
  vi.mocked(apiClient.put).mockResolvedValue({ status: "ok" });
  const user = renderPanel();

  const button = await screen.findByRole("button", {
    name: "Regenerate image",
  });
  await user.type(screen.getByLabelText("User"), "2");
  expect(button).toBeDisabled();
  await user.clear(screen.getByLabelText("User"));
  await user.type(screen.getByLabelText("User"), "ubuntu");
  expect(button).toBeEnabled();

  const reads = vi.mocked(apiClient.get).mock.calls.length;
  await user.click(button);
  await waitFor(() => {
    expect(vi.mocked(apiClient.get).mock.calls.length).toBeGreaterThan(reads);
  });
});
