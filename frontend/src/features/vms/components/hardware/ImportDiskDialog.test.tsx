import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { renderWithProviders } from "@/test/test-utils";
import { signOutForGood } from "@/test/late-toast-sessions";
import { apiClient } from "@/lib/api-client";
import { setPermissions } from "@/features/mappings/components/mappings-test-kit";
import { AddDeviceMenu } from "./AddDeviceMenu";
import { ImportDiskDialog } from "./ImportDiskDialog";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);
vi.mock("sonner", async () => (await import("@/test/mocks")).sonnerMock());

const mockedList = vi.mocked(apiClient.list);
const mockedGet = vi.mocked(apiClient.get);
const mockedPost = vi.mocked(apiClient.post);

const CLUSTER = "c1";
const VM = "vm-1";
const IMPORT = `/api/v1/clusters/${CLUSTER}/vms/${VM}/disks/import`;

beforeEach(() => {
  vi.resetAllMocks();
  setPermissions(["manage:vm_import"]);
  mockedList.mockResolvedValue([
    {
      storage: "store02",
      type: "dir",
      content: "import",
      shared: true,
      node: "pve-01",
    },
    {
      storage: "esxi01",
      type: "esxi",
      content: "import",
      shared: true,
      node: "pve-01",
    },
  ]);
  mockedGet.mockResolvedValue({
    node: "pve-01",
    storage: "store02",
    items: [
      {
        volid: "store02:import/appliance.ova",
        format: "ova",
        size: 1,
        ctime: 1,
        content: "import",
      },
      {
        volid: "store02:import/disk.qcow2",
        format: "qcow2",
        size: 1,
        ctime: 1,
        content: "import",
      },
    ],
  });
  mockedPost.mockResolvedValue({ upid: "", status: "dispatched" });
});

afterEach(() => {
  signOutForGood();
});

describe("Import hard disk", () => {
  // The dialog offers only a disk image of a non-ESXi import storage, takes the
  // options of Add disk, and posts them as one request to the import route.
  it("posts the picked image, target, bus and options", async () => {
    const user = userEvent.setup();
    renderWithProviders(
      <ImportDiskDialog
        clusterId={CLUSTER}
        vmId={VM}
        nodeName="pve-01"
        scsihw="virtio-scsi-single"
        diskStorages={[{ storage: "store01", type: "rbd", id: "s1" }]}
        onClose={vi.fn()}
      />,
    );
    const image = await screen.findByLabelText("Image");
    await waitFor(() => {
      expect(image).toHaveValue("store02:import/disk.qcow2");
    });
    expect(screen.queryByText("appliance.ova")).not.toBeInTheDocument();
    expect(screen.queryByRole("option", { name: "esxi01" })).toBeNull();

    await user.selectOptions(
      screen.getByLabelText("Target storage"),
      "store01",
    );
    await user.selectOptions(screen.getByLabelText("Cache"), "none");
    await user.click(screen.getByRole("button", { name: "Import" }));

    await waitFor(() => {
      expect(mockedPost).toHaveBeenCalledWith(IMPORT, {
        source: "store02:import/disk.qcow2",
        target_storage: "store01",
        bus: "scsi",
        options: "cache=none,iothread=1",
      });
    });
  });

  // The format list is what the node says the target store takes, not the
  // store type's guess (an rbd store would be raw only).
  it("lists the formats the node says the target store takes", async () => {
    const base = mockedList.getMockImplementation();
    mockedList.mockImplementation(async (path) =>
      path.includes("format=1")
        ? [
            {
              storage: "store01",
              type: "rbd",
              content: "images",
              formats: { supported: ["raw", "qcow2"], default: "raw" },
            },
          ]
        : (base?.(path) ?? []),
    );
    renderWithProviders(
      <ImportDiskDialog
        clusterId={CLUSTER}
        vmId={VM}
        nodeName="pve-01"
        scsihw=""
        diskStorages={[{ storage: "store01", type: "rbd", id: "s1" }]}
        onClose={vi.fn()}
      />,
    );
    const user = userEvent.setup();
    await user.selectOptions(
      await screen.findByLabelText("Target storage"),
      "store01",
    );
    const format = screen.getByLabelText("Format");
    await waitFor(() => {
      expect(
        Array.from((format as HTMLSelectElement).options).map((o) => o.value),
      ).toEqual(["raw", "qcow2"]);
    });
  });

  // A listing that failed or is still coming is not "no import storage".
  it.each([
    [
      "fails",
      () => Promise.reject(new Error("storage listing refused")),
      "storage listing refused",
    ],
    ["is pending", () => new Promise<never>(() => undefined), "Loading..."],
  ])("says so when the storage listing %s", async (_n, answer, text) => {
    mockedList.mockImplementation(answer);
    renderWithProviders(
      <ImportDiskDialog
        clusterId={CLUSTER}
        vmId={VM}
        nodeName="pve-01"
        scsihw=""
        diskStorages={[]}
        onClose={vi.fn()}
      />,
    );
    expect(
      await screen.findByRole("option", { name: text }),
    ).toBeInTheDocument();
    expect(screen.queryByText(/No import storage/)).toBeNull();
  });

  it("warns that unsaved Hardware edits are dropped", () => {
    renderWithProviders(
      <ImportDiskDialog
        clusterId={CLUSTER}
        vmId={VM}
        nodeName="pve-01"
        scsihw=""
        diskStorages={[]}
        onClose={vi.fn()}
      />,
    );
    expect(screen.getByText(/Save first to keep them/)).toBeInTheDocument();
  });

  it.each([
    ["without the import permission", ["manage:vm"], true],
    ["with it", ["manage:vm", "manage:vm_import"], false],
  ])("the menu entry, %s", async (_name, permissions, disabled) => {
    setPermissions(permissions);
    const user = userEvent.setup();
    renderWithProviders(
      <AddDeviceMenu
        config={{}}
        vmId={VM}
        clusterId={CLUSTER}
        nodeName="pve-01"
        diskStorages={[]}
        usbDevices={[]}
        pciDevices={[]}
        bridges={[]}
        isoFiles={[]}
        onAddDevice={vi.fn()}
        onAddCDROM={vi.fn()}
        onAddDisk={vi.fn()}
      />,
    );
    await user.click(screen.getByRole("button", { name: /add device/i }));
    const entry = await screen.findByRole("menuitem", {
      name: /import hard disk/i,
    });
    if (disabled) expect(entry).toHaveAttribute("aria-disabled", "true");
    else expect(entry).not.toHaveAttribute("aria-disabled", "true");
  });
});
