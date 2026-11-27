import { describe, it, expect, vi, beforeEach } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { renderWithProviders } from "@/test/test-utils";
import { apiClient } from "@/lib/api-client";
import { MoveDiskDialog } from "./DiskActions";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

const moveState = vi.hoisted(() => ({
  vars: undefined as Record<string, unknown> | undefined,
}));

vi.mock("@/features/vms/api/vm-queries", async (importOriginal) => {
  const actual =
    await importOriginal<typeof import("@/features/vms/api/vm-queries")>();
  return {
    ...actual,
    useMoveDisk: () => ({
      mutateAsync: (vars: Record<string, unknown>) => {
        moveState.vars = vars;
        return Promise.resolve({
          upid: "UPID:pve1:0001:0002:0003:qmmove:100:root@pam:",
        });
      },
      isPending: false,
      isError: false,
      error: null,
    }),
  };
});

const defaultProps = {
  clusterId: "c1",
  vmId: "vm-1",
  diskName: "scsi0",
  currentStorage: "local",
  currentFormat: "raw",
  storageOptions: [
    { storage: "local", type: "dir" },
    { storage: "nfs-store", type: "nfs" },
    { storage: "local-lvm", type: "lvmthin" },
  ],
};

async function openDialog() {
  const user = userEvent.setup();
  renderWithProviders(<MoveDiskDialog {...defaultProps} />);
  await user.click(screen.getByRole("button", { name: "Move" }));
  return user;
}

describe("MoveDiskDialog", () => {
  beforeEach(() => {
    moveState.vars = undefined;
  });

  it("excludes the storage the disk already lives on", async () => {
    await openDialog();
    const values = Array.from(
      screen.getByLabelText<HTMLSelectElement>("Target storage").options,
    ).map((o) => o.value);
    // "local" is the current storage — Proxmox rejects moving a disk onto it.
    expect(values).toEqual(["", "nfs-store", "local-lvm"]);
  });

  it("defaults delete-source off and explains what is kept", async () => {
    await openDialog();
    expect(screen.getByLabelText(/delete source/i)).not.toBeChecked();
    expect(screen.getByText(/kept as an unused disk/i)).toBeInTheDocument();
  });

  it("enables the format choice for file-based targets", async () => {
    const user = await openDialog();
    await user.selectOptions(
      screen.getByLabelText("Target storage"),
      "nfs-store",
    );
    expect(screen.getByLabelText("Format")).toBeEnabled();
  });

  it("preselects the source format so an untouched move preserves it", async () => {
    const user = await openDialog();
    await user.selectOptions(
      screen.getByLabelText("Target storage"),
      "nfs-store",
    );
    // Sending no format would let PVE fall back to the storage default.
    expect(screen.getByLabelText<HTMLSelectElement>("Format").value).toBe(
      "raw",
    );
    await user.click(screen.getByRole("button", { name: "Move disk" }));
    expect(moveState.vars).toMatchObject({ format: "raw" });
  });

  it("allows explicitly deferring to the storage default", async () => {
    const user = await openDialog();
    await user.selectOptions(
      screen.getByLabelText("Target storage"),
      "nfs-store",
    );
    await user.selectOptions(screen.getByLabelText("Format"), "");
    await user.click(screen.getByRole("button", { name: "Move disk" }));
    expect(moveState.vars).toMatchObject({ format: "" });
  });

  it("disables the format choice for block-backed targets", async () => {
    const user = await openDialog();
    await user.selectOptions(
      screen.getByLabelText("Target storage"),
      "local-lvm",
    );
    expect(screen.getByLabelText("Format")).toBeDisabled();
    expect(screen.getByText(/raw only/i)).toBeInTheDocument();
  });

  it("submits the chosen format, delete flag and bandwidth limit", async () => {
    const user = await openDialog();
    await user.selectOptions(
      screen.getByLabelText("Target storage"),
      "nfs-store",
    );
    await user.selectOptions(screen.getByLabelText("Format"), "qcow2");
    await user.type(screen.getByLabelText(/bandwidth limit/i), "51200");
    await user.click(screen.getByLabelText(/delete source/i));
    await user.click(screen.getByRole("button", { name: "Move disk" }));

    expect(moveState.vars).toMatchObject({
      clusterId: "c1",
      vmId: "vm-1",
      disk: "scsi0",
      storage: "nfs-store",
      format: "qcow2",
      deleteOriginal: true,
      bwlimitKib: 51200,
    });
  });

  it("drops a stale format when the target cannot honor it", async () => {
    const user = await openDialog();
    await user.selectOptions(
      screen.getByLabelText("Target storage"),
      "nfs-store",
    );
    await user.selectOptions(screen.getByLabelText("Format"), "qcow2");
    // Switching to a block-backed target must not send format=qcow2, which
    // Proxmox would reject.
    await user.selectOptions(
      screen.getByLabelText("Target storage"),
      "local-lvm",
    );
    await user.click(screen.getByRole("button", { name: "Move disk" }));

    expect(moveState.vars).toMatchObject({ storage: "local-lvm", format: "" });
  });

  it("blocks a non-numeric bandwidth limit", async () => {
    const user = await openDialog();
    await user.selectOptions(
      screen.getByLabelText("Target storage"),
      "nfs-store",
    );
    await user.type(screen.getByLabelText(/bandwidth limit/i), "-5");
    expect(screen.getByText(/whole number of KiB\/s/i)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Move disk" })).toBeDisabled();
  });
});

// Move disk asks the VM's node for each store's formats, as Proxmox's Move
// disk does: an LVM store with volume chains takes qcow2, which its type alone
// would not offer.
describe("MoveDiskDialog, a store's own formats", () => {
  it("offers qcow2 for an LVM store whose formats list it", async () => {
    vi.mocked(apiClient.get).mockResolvedValue({ id: "vm-1", node_id: "n1" });
    vi.mocked(apiClient.list).mockImplementation((path: string) =>
      Promise.resolve(
        path === "/api/v1/clusters/c1/nodes"
          ? [{ id: "n1", name: "pve-01" }]
          : path ===
              "/api/v1/clusters/c1/nodes/pve-01/storage?content=images&format=1"
            ? [
                {
                  storage: "store02",
                  type: "lvm",
                  formats: { supported: ["qcow2", "raw"], default: "raw" },
                },
              ]
            : [],
      ),
    );
    const user = userEvent.setup();
    renderWithProviders(
      <MoveDiskDialog
        {...defaultProps}
        storageOptions={[{ storage: "store02", type: "lvm" }]}
      />,
    );
    await user.click(screen.getByRole("button", { name: "Move" }));
    await user.selectOptions(
      screen.getByLabelText("Target storage"),
      "store02",
    );

    const format = screen.getByLabelText<HTMLSelectElement>("Format");
    await waitFor(() => {
      expect(format).toBeEnabled();
    });
    expect(Array.from(format.options).map((o) => o.value)).toEqual([
      "",
      "qcow2",
      "raw",
    ]);
  });
});
