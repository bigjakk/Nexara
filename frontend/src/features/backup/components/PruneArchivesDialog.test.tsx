import { beforeEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import { apiClient } from "@/lib/api-client";
import { renderWithProviders } from "@/test/test-utils";
import { fill, setupUser } from "@/test/user";
import type { PVEBackupArchive, PruneMark } from "../types/backup";
import { PruneArchivesDialog } from "./PruneArchivesDialog";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);
vi.mock("sonner", async () => (await import("@/test/mocks")).sonnerMock());

const MARKS: PruneMark[] = [
  {
    volid: "store01:backup/vzdump-qemu-107-2026_11_23-01_00_04.vma.zst",
    ctime: 1795395604,
    mark: "remove",
    type: "qemu",
    vmid: 107,
  },
  {
    volid: "store01:backup/vzdump-qemu-107-2026_11_24-01_00_04.vma.zst",
    ctime: 1795482004,
    mark: "keep",
    type: "qemu",
    vmid: 107,
  },
];

const GUEST = { storage: "store01", node: "", vmid: 107, type: "qemu" };

// The one to remove is an earlier guest's: its notes name another.
const ARCHIVES = MARKS.map((m, i): PVEBackupArchive => ({
  cluster_id: "c1",
  storage: "store01",
  node: "",
  storage_type: "nfs",
  volid: m.volid,
  vmid: 107,
  guest_type: "qemu",
  format: "vma.zst",
  size: 1024,
  ctime: m.ctime,
  notes: i === 0 ? "linux03" : "linux07",
  protected: false,
  verify_state: "",
  encrypted: false,
}));

beforeEach(() => {
  vi.clearAllMocks();
  vi.mocked(apiClient.list).mockResolvedValue(MARKS);
  vi.mocked(apiClient.delete).mockResolvedValue({ upid: "UPID:pve-01:1" });
});

// Remove sends the request its preview showed, with the volids it marked
// remove for the server to check again: the storage's own retention sends no
// counts, chosen counts all six, and a count changed after a preview drops it.
// A row an earlier guest's notes name is flagged.
describe("PruneArchivesDialog", () => {
  it.each([
    { mode: "the storage's retention", counts: {} },
    {
      mode: "chosen counts",
      counts: {
        keep_last: 2,
        keep_hourly: 0,
        keep_daily: 0,
        keep_weekly: 0,
        keep_monthly: 0,
        keep_yearly: 0,
      },
    },
  ])("previews and prunes by $mode", async ({ counts }) => {
    const user = setupUser();
    renderWithProviders(
      <PruneArchivesDialog
        clusterId="c1"
        vmid={107}
        kind="vm"
        guestName="linux07"
        places={[{ storage: "store01", node: "" }]}
        archives={ARCHIVES}
        notGuests={[]}
      />,
    );
    await user.click(screen.getByRole("button", { name: "Prune" }));
    const custom = "keep_last" in counts;
    if (custom) {
      await user.click(
        screen.getByRole("radio", { name: "This many of each" }),
      );
      fill(screen.getByLabelText("Last"), "3");
      await user.click(screen.getByRole("button", { name: "Preview" }));
      await screen.findByRole("button", { name: "Remove 1 backup" });
      fill(screen.getByLabelText("Last"), "2");
      expect(
        screen.queryByRole("button", { name: "Remove 1 backup" }),
      ).not.toBeInTheDocument();
    }
    await user.click(screen.getByRole("button", { name: "Preview" }));
    const remove = await screen.findByRole("button", {
      name: "Remove 1 backup",
    });
    expect(
      screen.getByText("Notes say linux03, not linux07"),
    ).toBeInTheDocument();
    await user.click(remove);

    const sent = { ...GUEST, ...counts };
    const previewed = String(vi.mocked(apiClient.list).mock.lastCall?.[0]);
    expect(
      Object.fromEntries(new URL(previewed, "http://x").searchParams),
    ).toEqual(
      Object.fromEntries(Object.entries(sent).map(([k, v]) => [k, String(v)])),
    );
    await waitFor(() => {
      expect(apiClient.delete).toHaveBeenCalledWith(
        "/api/v1/clusters/c1/backup-archives/prune",
        { ...sent, expect_remove: [MARKS[0]?.volid] },
      );
    });
  });
});
