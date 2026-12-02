import { beforeEach, describe, expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";
import { apiClient } from "@/lib/api-client";
import { renderWithProviders } from "@/test/test-utils";
import { grantPermissions } from "@/test/permissions";
import { setupUser } from "@/test/user";
import { PBSZFSPanel } from "./PBSZFSPanel";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);
vi.mock("sonner", async () => (await import("@/test/mocks")).sonnerMock());

const UNUSED_DISK = {
  name: "sdb",
  used: "unused",
  "disk-type": "hdd",
  status: "unknown",
  wearout: null,
  vendor: null,
  model: "disk02",
  wwn: null,
  size: 1073741824,
  serial: null,
  partitions: [],
  devpath: "/dev/sdb",
  gpt: false,
  rpm: null,
};

beforeEach(() => {
  vi.clearAllMocks();
  grantPermissions("view:pbs", "manage:pbs", "manage:backup");
  vi.mocked(apiClient.list).mockImplementation((path: unknown) =>
    Promise.resolve(String(path).includes("/disks/zfs") ? [] : [UNUSED_DISK]),
  );
  vi.mocked(apiClient.get).mockResolvedValue({ version: "4.2", release: "14" });
  vi.mocked(apiClient.post).mockResolvedValue({ upid: "UPID:pbs-01:2" });
});

describe("PBSZFSPanel", () => {
  // The dialog sends the pool's name, the disks picked and only what differs
  // from PBS's defaults, then shows the task.
  it("creates a pool with the fields it was given", async () => {
    const user = setupUser();
    renderWithProviders(<PBSZFSPanel pbsId="p1" />);

    await user.click(
      await screen.findByRole("button", { name: "Create: ZFS" }),
    );
    await user.type(await screen.findByLabelText("Name"), "pool01");
    await user.click(
      await screen.findByRole("checkbox", { name: /\/dev\/sdb/ }),
    );
    const ashift = screen.getByLabelText("ashift");
    await user.clear(ashift);
    await user.type(ashift, "13");
    await user.type(screen.getByLabelText("Record size"), "128k");
    await user.click(screen.getByRole("button", { name: "Create" }));

    expect(apiClient.post).toHaveBeenCalledWith(
      "/api/v1/pbs-servers/p1/node/disks/zfs",
      {
        name: "pool01",
        devices: ["sdb"],
        raidlevel: "single",
        ashift: 13,
        recordsize: "128k",
        add_datastore: true,
      },
    );
    expect(await screen.findByText("UPID:pbs-01:2")).toBeInTheDocument();
  });
});
