import { beforeEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { ApiClientError, apiClient } from "@/lib/api-client";
import { startDownload } from "@/lib/download";
import { renderWithProviders } from "@/test/test-utils";
import type { FileRestoreEntry } from "../api/file-restore-queries";
import { FileRestoreDialog } from "./FileRestoreDialog";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);
vi.mock("@/lib/download", () => ({ startDownload: vi.fn() }));

const b64 = (path: string) => btoa(path);
const dir = (text: string): FileRestoreEntry => ({
  filepath: b64(`/${text}`),
  type: "d",
  text,
  leaf: false,
});
const SOURCE = {
  kind: "archive",
  clusterId: "c1",
  volid: "store01:backup/vm/101/2026-11-24T01:00:04Z",
  node: "",
} as const;
const starting = () =>
  new ApiClientError(503, { error: "unavailable", message: "starting" });

// Proxmox's File Restore window opens every drive of a VM backup, a
// container's lone archive, and asks again while the restore VM starts (503).
describe("FileRestoreDialog", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    // The top level, and the entries under the first directory.
    vi.mocked(apiClient.list).mockImplementation((path: unknown) => {
      const q = new URL(String(path), "http://x").searchParams;
      const top = q.get("filepath") === "/";
      return Promise.resolve(
        top ? [dir("drive-scsi0"), dir("drive-scsi1")] : [dir("part-1")],
      );
    });
  });

  it.each([
    { name: "a VM backup opens every drive", isVM: true, tops: 2, reads: 3 },
    {
      name: "a container's two archives stay closed",
      isVM: false,
      tops: 2,
      reads: 1,
    },
  ])("$name", async ({ isVM, tops, reads }) => {
    renderWithProviders(
      <FileRestoreDialog
        source={SOURCE}
        name="vm/101"
        isVM={isVM}
        onClose={vi.fn()}
      />,
    );
    expect(await screen.findByText("drive-scsi0")).toBeInTheDocument();
    expect(screen.getAllByText(/^drive-scsi/)).toHaveLength(tops);
    expect(vi.mocked(apiClient.list)).toHaveBeenCalledTimes(reads);
  });

  it("opens a container's one archive", async () => {
    vi.mocked(apiClient.list).mockImplementation((path: unknown) =>
      Promise.resolve(
        String(path).includes(`filepath=${encodeURIComponent("/")}`)
          ? [dir("root.pxar")]
          : [dir("etc")],
      ),
    );
    renderWithProviders(
      <FileRestoreDialog
        source={SOURCE}
        name="ct/101"
        isVM={false}
        onClose={vi.fn()}
      />,
    );
    expect(await screen.findByText("etc")).toBeInTheDocument();
  });

  it("asks again after a 503 and then lists", async () => {
    vi.mocked(apiClient.list).mockRejectedValueOnce(starting());
    vi.mocked(apiClient.list).mockResolvedValue([dir("etc")]);
    renderWithProviders(
      <FileRestoreDialog
        source={SOURCE}
        name="ct/101"
        isVM={false}
        onClose={vi.fn()}
      />,
    );
    expect(
      await screen.findByText("etc", {}, { timeout: 4000 }),
    ).toBeInTheDocument();
    expect(vi.mocked(apiClient.list)).toHaveBeenCalledTimes(3);
  });

  // A directory's .tar.zst mints a ticket with tar on and starts the stream
  // from it; the browser never holds the file.
  it("downloads a directory as tar.zst through a ticket", async () => {
    vi.mocked(apiClient.post).mockResolvedValue({ ticket: "t0ken" });
    const user = userEvent.setup();
    renderWithProviders(
      <FileRestoreDialog
        source={SOURCE}
        name="ct/101"
        isVM={false}
        onClose={vi.fn()}
      />,
    );
    await user.click(await screen.findByText("drive-scsi0"));
    await user.click(screen.getByRole("button", { name: /Download as/ }));
    await user.click(await screen.findByRole("menuitem", { name: ".tar.zst" }));
    await waitFor(() => {
      expect(startDownload).toHaveBeenCalledWith("/api/v1/downloads/t0ken");
    });
    expect(apiClient.post).toHaveBeenCalledWith(
      "/api/v1/clusters/c1/backup-archives/file-restore/download",
      expect.objectContaining({
        filepath: b64("/drive-scsi0"),
        tar: true,
        directory: true,
      }),
    );
  });
});
