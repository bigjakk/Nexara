import { beforeEach, describe, expect, it, vi } from "vitest";
import { screen, within } from "@testing-library/react";
import { apiClient } from "@/lib/api-client";
import { formatBytes } from "@/lib/format";
import { renderWithProviders } from "@/test/test-utils";
import { grantPermissions } from "@/test/permissions";
import { setupUser } from "@/test/user";
import { PBSDisksPanel } from "./PBSDisksPanel";
import type { PBSDisk } from "./pbs-disks-queries";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);
vi.mock("sonner", async () => (await import("@/test/mocks")).sonnerMock());

const DISK = {
  "disk-type": "ssd",
  status: "passed",
  wearout: 98,
  vendor: null,
  model: "disk01",
  wwn: null,
  size: 107374182400,
  serial: "SN0001",
  gpt: true,
  rpm: null,
};

// PBS's list with partitions: sda holds a mounted partition, sdb is free.
const DISKS: PBSDisk[] = [
  {
    ...DISK,
    name: "sda",
    used: "partitions",
    devpath: "/dev/sda",
    partitions: [
      {
        name: "sda1",
        used: "filesystem",
        mounted: true,
        filesystem: "ext4",
        devpath: "/dev/sda1",
        size: 1073741824,
        gpt: true,
        uuid: null,
      },
    ],
  },
  {
    ...DISK,
    name: "sdb",
    used: "unused",
    devpath: "/dev/sdb",
    partitions: [],
    serial: "SN0002",
  },
];

beforeEach(() => {
  vi.clearAllMocks();
  grantPermissions(
    "view:pbs",
    "manage:pbs",
    "delete:pbs",
    "delete:backup",
    "manage:backup",
  );
  vi.mocked(apiClient.list).mockImplementation((path: unknown) =>
    Promise.resolve(String(path).includes("/node/disks") ? DISKS : []),
  );
  vi.mocked(apiClient.get).mockResolvedValue({ version: "4.2", release: "14" });
  vi.mocked(apiClient.put).mockResolvedValue({ upid: "UPID:pbs-01:1" });
});

describe("PBSDisksPanel", () => {
  // A disk in use is wiped only once its device path is typed; a free one asks
  // once. Either starts the wipe task and opens it.
  it.each([
    { disk: "sda", device: "/dev/sda", typed: true },
    { disk: "sda1", device: "/dev/sda1", typed: true },
    { disk: "sdb", device: "/dev/sdb", typed: false },
  ])(
    "wipes $disk, typing its path: $typed",
    async ({ disk, device, typed }) => {
      const user = setupUser();
      renderWithProviders(<PBSDisksPanel pbsId="p1" />);

      await user.click(
        await screen.findByRole(
          "button",
          { name: `Actions for ${device}` },
          { timeout: 10_000 },
        ),
      );
      await user.click(screen.getByRole("menuitem", { name: "Wipe Disk" }));
      const dialog = await screen.findByRole(
        "alertdialog",
        {},
        { timeout: 10_000 },
      );
      const wipe = within(dialog).getByRole("button", { name: "Wipe" });
      // The confirm describes what is wiped: a partition's size, not its disk's,
      // and no serial.
      if (disk === "sda1") {
        expect(
          within(dialog).getByText(`Size: ${formatBytes(1073741824)}`),
        ).toBeInTheDocument();
        expect(within(dialog).queryByText(/Serial/)).toBeNull();
      }
      if (typed) {
        expect(wipe).toBeDisabled();
        await user.type(within(dialog).getByRole("textbox"), device);
      }
      await user.click(wipe);

      expect(apiClient.put).toHaveBeenCalledWith(
        "/api/v1/pbs-servers/p1/node/disks/wipedisk",
        { disk },
      );
      expect(
        await screen.findByText("UPID:pbs-01:1", {}, { timeout: 10_000 }),
      ).toBeInTheDocument();
    },
  );
});
