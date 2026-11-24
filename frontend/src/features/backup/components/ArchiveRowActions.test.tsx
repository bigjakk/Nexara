import { beforeEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor, within } from "@testing-library/react";
import { apiClient } from "@/lib/api-client";
import { renderWithProviders } from "@/test/test-utils";
import { grantPermissions } from "@/test/permissions";
import { setupUser } from "@/test/user";
import type { PVEBackupArchive } from "../types/backup";
import { ArchiveRowActions } from "./ArchiveRowActions";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);
vi.mock("sonner", async () => (await import("@/test/mocks")).sonnerMock());

const VOLID = "local:backup/vzdump-qemu-107-2026_11_20-01_00_04.vma.zst";
const ARCHIVE: PVEBackupArchive = {
  cluster_id: "c1",
  storage: "local",
  node: "pve-02",
  storage_type: "dir",
  volid: VOLID,
  vmid: 107,
  guest_type: "qemu",
  format: "vma.zst",
  size: 1024,
  ctime: 1795482004,
  notes: "line 1",
  protected: false,
  verify_state: "",
  encrypted: false,
};
const NOTE = "line 1\nline 2";
const REF = { volid: VOLID, node: "pve-02" };

type User = ReturnType<typeof setupUser>;

async function fromMenu(user: User, item: string) {
  await user.click(screen.getByRole("button", { name: "More actions" }));
  await user.click(screen.getByRole("menuitem", { name: item }));
}

beforeEach(() => {
  vi.clearAllMocks();
  grantPermissions("manage:backup", "delete:backup");
  vi.mocked(apiClient.list).mockResolvedValue([]);
  vi.mocked(apiClient.get).mockResolvedValue({ notes: NOTE });
  vi.mocked(apiClient.put).mockResolvedValue({ status: "ok" });
  vi.mocked(apiClient.delete).mockResolvedValue({ upid: "UPID:pve-01:1" });
});

describe("ArchiveRowActions", () => {
  // Every route names the archive by its volid and its node (here a local
  // storage's; "" for a shared one); the note is saved whole, from the full
  // note read when it opens.
  it.each([
    {
      action: "Delete",
      run: async (user: User) => {
        await user.click(
          screen.getByRole("button", { name: "Delete archive" }),
        );
        await user.click(
          within(screen.getByRole("alertdialog")).getByRole("button", {
            name: "Delete",
          }),
        );
      },
      sent: () => {
        expect(apiClient.delete).toHaveBeenCalledWith(
          "/api/v1/clusters/c1/backup-archives",
          REF,
        );
      },
    },
    {
      action: "Protect",
      run: (user: User) => fromMenu(user, "Protect"),
      sent: () => {
        expect(apiClient.put).toHaveBeenCalledWith(
          "/api/v1/clusters/c1/backup-archives/protected",
          { ...REF, protected: true },
        );
      },
    },
    {
      action: "Edit notes",
      run: async (user: User) => {
        await fromMenu(user, "Edit notes");
        const field = await screen.findByLabelText("Note");
        await waitFor(() => {
          expect(field).toHaveValue(NOTE);
        });
        await user.click(screen.getByRole("button", { name: "Save" }));
      },
      sent: () => {
        expect(apiClient.get).toHaveBeenCalledWith(
          `/api/v1/clusters/c1/backup-archives/notes?${new URLSearchParams(REF).toString()}`,
        );
        expect(apiClient.put).toHaveBeenCalledWith(
          "/api/v1/clusters/c1/backup-archives/notes",
          { ...REF, notes: NOTE },
        );
      },
    },
  ])("$action sends the archive as the routes name it", async (row) => {
    const user = setupUser();
    renderWithProviders(<ArchiveRowActions archive={ARCHIVE} readable />);
    await row.run(user);
    await waitFor(row.sent);
  });

  // Restore, the note and protection take manage:backup, a delete
  // delete:backup; a protected archive cannot be deleted until it is not.
  it.each([
    {
      grants: ["manage:backup", "delete:backup"],
      archive: { ...ARCHIVE, protected: true },
      shown: { Restore: true, "Delete archive": false, "More actions": true },
    },
    {
      grants: ["manage:backup"],
      archive: ARCHIVE,
      shown: { Restore: true, "More actions": true },
    },
    {
      grants: ["delete:backup"],
      archive: ARCHIVE,
      shown: { "Delete archive": true },
    },
  ])("with $grants it offers $shown", ({ grants, archive, shown }) => {
    grantPermissions(...grants);
    renderWithProviders(<ArchiveRowActions archive={archive} readable />);
    for (const name of ["Restore", "Delete archive", "More actions"]) {
      const button = screen.queryByRole("button", { name });
      const enabled = (shown as Record<string, boolean | undefined>)[name];
      if (enabled === undefined) {
        expect(button).not.toBeInTheDocument();
      } else {
        expect(button?.hasAttribute("disabled")).toBe(!enabled);
      }
    }
  });
});
