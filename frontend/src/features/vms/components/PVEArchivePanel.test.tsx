import { describe, expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";
import { apiClient } from "@/lib/api-client";
import { renderWithProviders } from "@/test/test-utils";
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
});
