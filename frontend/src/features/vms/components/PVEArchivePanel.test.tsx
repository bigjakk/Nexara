import { beforeEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor, within } from "@testing-library/react";
import { toast } from "sonner";
import { apiClient } from "@/lib/api-client";
import { renderWithProviders } from "@/test/test-utils";
import { grantPermissions } from "@/test/permissions";
import { setupUser } from "@/test/user";
import { SHOW_MORE_FIRST } from "@/hooks/useShowMore";
import type {
  GuestPVEArchives,
  PVEBackupArchive,
  PVEBackupListing,
} from "@/features/backup/types/backup";
import { PVEArchivePanel } from "./PVEArchivePanel";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);
vi.mock("sonner", async () => (await import("@/test/mocks")).sonnerMock());

function listing(
  storage: string,
  node: string,
  over: Partial<PVEBackupListing> = {},
): PVEBackupListing {
  return {
    cluster_id: "c1",
    storage,
    node,
    storage_type: node ? "dir" : "nfs",
    state: "listed",
    visibility: "all",
    read_node: node || "pve-01",
    error: "",
    listed_at: "2026-11-24T05:04:00Z",
    checked_at: "2026-11-24T07:05:00Z",
    ...over,
  };
}

function archive(
  storage: string,
  node: string,
  ctime: number,
): PVEBackupArchive {
  return {
    cluster_id: "c1",
    storage,
    node,
    storage_type: node ? "dir" : "nfs",
    volid: `${storage}:backup/vzdump-qemu-107-${String(ctime)}.vma.zst`,
    vmid: 107,
    guest_type: "qemu",
    format: "vma.zst",
    size: 7408779264,
    ctime,
    notes: "linux07",
    protected: false,
    verify_state: "",
    encrypted: false,
  };
}

function serve(body: GuestPVEArchives) {
  vi.mocked(apiClient.get).mockResolvedValue(body);
}

beforeEach(() => {
  vi.clearAllMocks();
  vi.mocked(apiClient.list).mockResolvedValue([]);
});

describe("PVEArchivePanel", () => {
  // A storage that could not be read, or whose backups the token may not see,
  // says so instead of passing for one without backups; an archive on another
  // node's local storage says which node can restore it.
  it("lists the archives and says what it could not read", async () => {
    serve({
      items: [
        archive("store01", "", 1795482004),
        archive("local", "pve-02", 1790979291),
      ],
      total: 2,
      listings: [
        listing("store01", "", {
          state: "unreadable",
          error: "storage 'store01' is not online",
        }),
        listing("local", "pve-02"),
        listing("store03", "", { visibility: "none" }),
      ],
    });
    renderWithProviders(
      <PVEArchivePanel clusterId="c1" vmid={107} nodeName="pve-01" kind="vm" />,
    );
    expect(
      await screen.findByText(
        /store01 could not be read: storage 'store01' is not online/,
      ),
    ).toBeInTheDocument();
    expect(
      screen.getByText(/API token cannot see the backups on store03/),
    ).toBeInTheDocument();
    expect(screen.getByText("Only pve-02 can restore it")).toBeInTheDocument();
    expect(
      screen.getByText("2 archives on local (pve-02), store01"),
    ).toBeInTheDocument();
    expect(vi.mocked(apiClient.get)).toHaveBeenCalledWith(
      "/api/v1/clusters/c1/backup-archives?vmid=107",
    );
  });

  it("shows the newest archives and folds the rest", async () => {
    const count = SHOW_MORE_FIRST + 2;
    serve({
      items: Array.from({ length: count }, (_, i) =>
        archive("store01", "", 1795482004 - i * 86400),
      ),
      total: count,
      listings: [listing("store01", "")],
    });
    renderWithProviders(
      <PVEArchivePanel clusterId="c1" vmid={107} nodeName="pve-01" kind="vm" />,
    );
    expect(
      await screen.findByRole("button", { name: "Show 2 more" }),
    ).toBeInTheDocument();
    // The header row, then the newest archives.
    expect(screen.getAllByRole("row")).toHaveLength(SHOW_MORE_FIRST + 1);
  });

  it("names the storages it checked when it found nothing", async () => {
    serve({
      items: [],
      total: 0,
      listings: [
        listing("store01", ""),
        listing("datastore01", "", { state: "registered_pbs" }),
      ],
    });
    renderWithProviders(
      <PVEArchivePanel clusterId="c1" vmid={112} nodeName="pve-01" kind="ct" />,
    );
    expect(
      await screen.findByText("No archives of CT 112 on store01."),
    ).toBeInTheDocument();
  });

  // The server acts only on an archive whose storage was read at its last
  // listing, so the row of one it could not read offers nothing.
  it("offers the actions on a row whose storage was read", async () => {
    grantPermissions("manage:backup", "delete:backup");
    vi.mocked(apiClient.list).mockResolvedValue([]);
    serve({
      items: [
        archive("store01", "", 1795482004),
        archive("local", "pve-02", 1790979291),
      ],
      total: 2,
      listings: [
        listing("store01", "", { state: "unreadable", error: "timeout" }),
        listing("local", "pve-02"),
      ],
    });
    renderWithProviders(
      <PVEArchivePanel clusterId="c1" vmid={107} nodeName="pve-01" kind="vm" />,
    );
    await screen.findByText(/store01 could not be read/);
    const [, unread, read] = screen.getAllByRole("row") as [
      HTMLElement,
      HTMLElement,
      HTMLElement,
    ];
    expect(within(unread).getByText("Read-only")).toBeInTheDocument();
    expect(
      within(read).getByRole("button", { name: "Delete archive" }),
    ).toBeEnabled();
    // A prune is offered for the storage that was read.
    expect(screen.getByRole("button", { name: "Prune" })).toBeInTheDocument();
  });

  // A listing that outlives the server's wait goes on, and its event updates
  // the list: the panel says so rather than showing the old list as new.
  it("refreshes the cluster's listing and reads the archives again", async () => {
    serve({ items: [], total: 0, listings: [listing("store01", "")] });
    vi.mocked(apiClient.post).mockResolvedValue({ status: "listing" });
    const user = setupUser();
    renderWithProviders(
      <PVEArchivePanel clusterId="c1" vmid={107} nodeName="pve-01" kind="vm" />,
    );
    await user.click(await screen.findByRole("button", { name: "Refresh" }));
    expect(apiClient.post).toHaveBeenCalledWith(
      "/api/v1/clusters/c1/backup-archives/refresh",
    );
    await waitFor(() => {
      expect(apiClient.get).toHaveBeenCalledTimes(2);
    });
    expect(toast.info).toHaveBeenCalledWith(
      "Still listing the backup storages. The list updates when that finishes.",
    );
  });
});

// An archive whose notes name another guest is flagged on its row (the rule is
// notesNameAnother's).
it("flags an archive whose notes name another guest", async () => {
  serve({
    items: [{ ...archive("store01", "", 1795482004), notes: "linux03" }],
    total: 1,
    listings: [listing("store01", "")],
  });
  renderWithProviders(
    <PVEArchivePanel
      clusterId="c1"
      vmid={107}
      nodeName="pve-01"
      kind="vm"
      guestName="linux07"
    />,
  );
  expect(
    await screen.findByText("Notes say linux03, not linux07"),
  ).toBeInTheDocument();
});

// Without the backup grants a row offers only the configuration, on view of its
// guest's kind: a VM's former container's archive offers nothing to a role
// that may not view containers, and no row offering one, no Actions column.
it.each([
  ["qemu", true],
  ["lxc", false],
] as const)(
  "with view:vm, a %s archive keeps an Actions column: %s",
  async (guestType, shown) => {
    grantPermissions("view:backup", "view:vm");
    serve({
      items: [{ ...archive("store01", "", 1795482004), guest_type: guestType }],
      total: 1,
      listings: [listing("store01", "")],
    });
    renderWithProviders(
      <PVEArchivePanel clusterId="c1" vmid={107} nodeName="pve-01" kind="vm" />,
    );
    await screen.findByText("linux07");
    expect(
      screen.queryByRole("columnheader", { name: "Actions" }) !== null,
    ).toBe(shown);
  },
);
