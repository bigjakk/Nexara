import { describe, expect, it, vi } from "vitest";
import { screen, within } from "@testing-library/react";
import { apiClient } from "@/lib/api-client";
import { renderWithProviders } from "@/test/test-utils";
import { grantPermissions } from "@/test/permissions";
import { setupUser } from "@/test/user";
import type { PVEBackupArchiveListed, PVEBackupStorage } from "../types/backup";
import { PVEArchiveTable } from "./PVEArchiveTable";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

const archive = (cluster: string, guest: string): PVEBackupArchiveListed => ({
  cluster_id: cluster,
  cluster_name: cluster === "c1" ? "cluster01" : "cluster02",
  guest_name: guest,
  storage: "store01",
  node: "",
  storage_type: "nfs",
  volid: "store01:backup/vzdump-qemu-107-2026_11_20-01_00_04.vma.zst",
  vmid: 107,
  guest_type: "qemu",
  format: "vma.zst",
  size: 1024,
  ctime: 1795482004,
  notes: "",
  protected: false,
  verify_state: "",
  encrypted: false,
});

const listing = (
  cluster: string,
  state: PVEBackupStorage["state"],
): PVEBackupStorage => ({
  cluster_id: cluster,
  cluster_name: cluster === "c1" ? "cluster01" : "cluster02",
  storage: "store01",
  node: "",
  storage_type: "nfs",
  state,
  visibility: "all",
  read_node: "pve-01",
  error: "",
  listed_at: "2026-11-24T05:04:00Z",
  checked_at: "2026-11-24T07:05:00Z",
  archive_count: 1,
  guest_count: 1,
  total_size: 1024,
  newest_ctime: 1795482004,
});

describe("PVEArchiveTable", () => {
  // An action rests on the archive's own listing having been read: the same
  // storage on another cluster says nothing about it.
  it("offers the actions on an archive whose listing was read", async () => {
    grantPermissions("manage:backup", "delete:backup");
    vi.mocked(apiClient.list).mockImplementation((path: string) =>
      Promise.resolve(
        path === "/api/v1/backup-archives"
          ? [archive("c1", "linux01"), archive("c2", "linux02")]
          : path === "/api/v1/backup-storages"
            ? [listing("c1", "unreadable"), listing("c2", "listed")]
            : [],
      ),
    );
    renderWithProviders(<PVEArchiveTable />);
    const row = (guest: string) =>
      screen.getByText(guest).closest("tr") as HTMLElement;
    await screen.findByText("linux01");
    expect(within(row("linux01")).getByText("Read-only")).toBeInTheDocument();
    expect(
      within(row("linux02")).getByRole("button", { name: "Delete archive" }),
    ).toBeEnabled();
  });
});

// An archive whose notes name another guest than the VMID's is flagged under
// the guest (the rule is notesNameAnother's).
it("flags an archive whose notes name another guest", async () => {
  vi.mocked(apiClient.list).mockImplementation((path: string) =>
    Promise.resolve(
      path === "/api/v1/backup-archives"
        ? [{ ...archive("c1", "linux01"), notes: "linux03" }]
        : [],
    ),
  );
  renderWithProviders(<PVEArchiveTable />);
  const row = (await screen.findByText("linux01")).closest("tr") as HTMLElement;
  expect(
    within(row).getByText("Notes say linux03, not linux01"),
  ).toBeInTheDocument();
});

// The archives no guest holds the VMID of are one filter away.
it("filters to the archives no guest holds", async () => {
  vi.mocked(apiClient.list).mockImplementation((path: string) =>
    Promise.resolve(
      path === "/api/v1/backup-archives"
        ? [
            archive("c1", "linux01"),
            { ...archive("c1", "linux02"), guest_name: null, vmid: 131 },
          ]
        : [],
    ),
  );
  const user = setupUser();
  renderWithProviders(<PVEArchiveTable />);
  await screen.findByText("linux01");
  await user.click(
    screen.getByRole("checkbox", {
      name: "Only archives no guest holds (1)",
    }),
  );
  expect(screen.queryByText("linux01")).not.toBeInTheDocument();
  expect(screen.getByText("No guest holds VMID 131")).toBeInTheDocument();
});

// "Guest is None" beside another Guest filter reads ticked, and unticking
// drops only that filter.
it("keeps a Guest filter beside the orphans box", async () => {
  vi.mocked(apiClient.list).mockImplementation((path: string) =>
    Promise.resolve(
      path === "/api/v1/backup-archives"
        ? [
            archive("c1", "linux01"),
            {
              ...archive("c1", "linux02"),
              guest_name: null,
              vmid: 131,
              volid: "store01:backup/b",
            },
            {
              ...archive("c1", "linux03"),
              vmid: 132,
              volid: "store01:backup/c",
            },
          ]
        : [],
    ),
  );
  const user = setupUser();
  renderWithProviders(<PVEArchiveTable />);
  await screen.findByText("linux01");
  const box = screen.getByRole("checkbox", {
    name: "Only archives no guest holds (1)",
  });
  await user.type(
    screen.getByRole("combobox", { name: "Search archives" }),
    "-guest:linux01{Enter}",
  );
  await user.click(box);
  expect(box).toBeChecked();
  expect(screen.getByText("No guest holds VMID 131")).toBeInTheDocument();
  await user.click(box);
  expect(box).not.toBeChecked();
  expect(
    screen.getByRole("button", { name: "Change filter: Guest is not linux01" }),
  ).toBeInTheDocument();
  expect(screen.getByText("linux03")).toBeInTheDocument();

  // A "Guest is not None" filter is replaced by ticking, not left to empty the list.
  await user.type(
    screen.getByRole("combobox", { name: "Search archives" }),
    "-guest:none{Enter}",
  );
  await user.click(box);
  expect(box).toBeChecked();
  expect(screen.getByText("No guest holds VMID 131")).toBeInTheDocument();
});

// An archive's actions take manage:backup, delete:backup, or view on its
// guest's kind (its configuration): the Actions column stays while any row
// offers one, and goes where none does, as a container's archive on view:vm.
it.each<[string[], PVEBackupArchiveListed["guest_type"][], boolean]>([
  [["view:backup"], ["qemu"], false],
  [["view:backup", "view:vm"], ["lxc", "qemu"], true],
  [["view:backup", "view:vm"], ["lxc"], false],
])(
  "with %j, archives of %j keep an Actions column: %s",
  async (permissions, kinds, shown) => {
    grantPermissions(...permissions);
    vi.mocked(apiClient.list).mockImplementation((path: string) =>
      Promise.resolve(
        path === "/api/v1/backup-archives"
          ? kinds.map((kind, i) => ({
              ...archive("c1", `linux0${String(i + 1)}`),
              guest_type: kind,
              volid: `store01:backup/${String(i)}`,
            }))
          : path === "/api/v1/backup-storages"
            ? [listing("c1", "listed")]
            : [],
      ),
    );
    renderWithProviders(<PVEArchiveTable />);

    await screen.findByText("linux01");
    expect(
      screen.queryByRole("columnheader", { name: "Actions" }) !== null,
    ).toBe(shown);
  },
);
