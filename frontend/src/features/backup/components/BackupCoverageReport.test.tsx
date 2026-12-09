import { expect, it, vi } from "vitest";
import { screen, within } from "@testing-library/react";
import { renderWithProviders } from "@/test/test-utils";
import { setupUser } from "@/test/user";
import { apiClient } from "@/lib/api-client";
import { BackupCoverageReport } from "./BackupCoverageReport";
import type { BackupCoverageEntry } from "../types/backup";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

function guest(
  vmid: number,
  name: string,
  coverage_status: BackupCoverageEntry["coverage_status"],
): BackupCoverageEntry {
  return {
    vmid,
    name,
    type: "qemu",
    status: "running",
    cluster_id: "c1",
    cluster_name: "cluster01",
    latest_backup: null,
    backup_count: 0,
    coverage_status,
    eligibility:
      coverage_status === "not_eligible" ? "veeam_worker" : "eligible",
    veeam_capable: true,
    veeam: null,
    veeam_checked: false,
    pve: null,
    providers: coverage_status === "recent" ? ["pbs"] : [],
    protection:
      coverage_status === "recent"
        ? "pbs"
        : coverage_status === "not_eligible"
          ? "not_eligible"
          : "none",
    in_backup_job: null,
    last_run: null,
    failed_runs: 0,
  };
}

// The figures are the table's filter: pressing one lists only those guests,
// pressing it again lists them all.
it("filters the guests by the figure that is pressed", async () => {
  const user = setupUser();
  vi.mocked(apiClient.list).mockResolvedValue([
    guest(100, "linux01", "recent"),
    guest(101, "linux02", "stale"),
    guest(102, "vbr01-worker01", "not_eligible"),
  ]);
  renderWithProviders(<BackupCoverageReport />);

  const stale = await screen.findByRole("button", { name: /^Stale/ });
  expect(screen.getByText("linux01")).toBeInTheDocument();

  await user.click(stale);
  expect(stale).toHaveAttribute("aria-pressed", "true");
  expect(screen.queryByText("linux01")).toBeNull();
  expect(screen.getByText("linux02")).toBeInTheDocument();

  await user.click(stale);
  expect(screen.getByText("linux01")).toBeInTheDocument();

  // Backup targets counts every guest but Veeam's own, so pressing it lists
  // those and no others; All lists Veeam's own again.
  expect(screen.getByText("vbr01-worker01")).toBeInTheDocument();
  await user.click(screen.getByRole("button", { name: /^Backup targets/ }));
  expect(screen.queryByText("vbr01-worker01")).toBeNull();
  expect(screen.getByText("linux02")).toBeInTheDocument();
  // The figure is the search's Coverage chip: removing the chip lists all.
  await user.click(
    screen.getByRole("button", {
      name: "Remove filter: Coverage is Protected, Stale or No backup",
    }),
  );
  expect(screen.getByText("vbr01-worker01")).toBeInTheDocument();
});

// A guest's state is read beside its run state: a paused VM's is not Running.
it("shows a halted guest in its halted state", async () => {
  vi.mocked(apiClient.list).mockResolvedValue([
    { ...guest(100, "linux01", "recent"), run_state: "watchdog" },
  ]);
  renderWithProviders(<BackupCoverageReport />);

  expect(await screen.findByText("Watchdog fired")).toBeInTheDocument();
});

// A guest only Proxmox VE backs up is protected by it, with its archives
// counted: the guest the report used to call "No backup".
it("names Proxmox VE as what protects a guest backed up to its storage", async () => {
  vi.mocked(apiClient.list).mockResolvedValue([
    {
      ...guest(107, "linux07", "recent"),
      protection: "none",
      providers: ["pve"],
      pve: {
        archive_count: 9,
        latest_archive: Math.floor(Date.now() / 1000) - 3 * 3600,
        archive_bytes: 0,
        storages: ["store01"],
      },
    },
  ]);
  renderWithProviders(<BackupCoverageReport />);

  const row = (await screen.findByText("linux07")).closest("tr");
  expect(
    within(row as HTMLElement).getByText("Proxmox VE"),
  ).toBeInTheDocument();
  expect(within(row as HTMLElement).getByText("3h ago")).toBeInTheDocument();
  expect(within(row as HTMLElement).getByText("9")).toBeInTheDocument();
});

// A guest's row says when its runs are failing, and when no Proxmox VE job
// covers a guest with no backup (the logic is coverageNotes').
it("notes failing runs and a guest in no backup job", async () => {
  vi.mocked(apiClient.list).mockResolvedValue([
    { ...guest(101, "linux01", "recent"), in_backup_job: true, failed_runs: 2 },
    { ...guest(102, "linux02", "none"), in_backup_job: false },
  ]);
  renderWithProviders(<BackupCoverageReport />);

  const row = async (name: string) =>
    (await screen.findByText(name)).closest("tr") as HTMLElement;
  expect(
    within(await row("linux01")).getByText("Last 2 runs failed"),
  ).toBeInTheDocument();
  expect(
    within(await row("linux02")).getByText("In no Proxmox VE backup job"),
  ).toBeInTheDocument();
});
