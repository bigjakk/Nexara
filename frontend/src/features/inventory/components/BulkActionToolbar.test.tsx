import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, screen, waitFor } from "@testing-library/react";
import type { Table } from "@tanstack/react-table";
import { apiClient } from "@/lib/api-client";
import { renderWithProviders } from "@/test/test-utils";
import { setupUser } from "@/test/user";
import { GUEST_ACTION_PERMISSIONS, grantPermissions } from "@/test/permissions";
import type { InventoryRow } from "../types/inventory";
import { BulkActionToolbar } from "./BulkActionToolbar";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

const row = {
  original: {
    type: "vm",
    clusterId: "c1",
    id: "vm-1",
    status: "stopped",
    haState: "",
  },
};
function tableOf(rows: { original: object }[]) {
  return {
    getFilteredSelectedRowModel: () => ({ rows }),
    resetRowSelection: vi.fn(),
  } as unknown as Table<InventoryRow>;
}
const table = tableOf([row]);

const PURGE = "Purge from job configurations";

// The boxes free disks on every storage: neither a confirmed delete nor a
// dismissed dialog may leave them ticked for the next one.
describe("bulk delete", () => {
  beforeEach(() => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  it.each([
    ["a confirmed delete", "Delete 1 resource"],
    ["Escape", null],
  ])("opens unticked again after %s", async (_, confirm) => {
    grantPermissions(...GUEST_ACTION_PERMISSIONS);
    vi.mocked(apiClient.delete).mockResolvedValue({ upid: "", status: "OK" });
    const user = setupUser();
    renderWithProviders(<BulkActionToolbar table={table} />);

    async function openDialog() {
      await user.click(
        await screen.findByRole("button", { name: "More bulk actions" }),
      );
      await user.click(await screen.findByRole("menuitem", { name: "Delete" }));
    }
    await openDialog();
    await user.click(screen.getByLabelText(PURGE));
    expect(screen.getByLabelText(PURGE)).toBeChecked();
    if (confirm) {
      await user.click(screen.getByRole("button", { name: confirm }));
      await waitFor(() => {
        expect(apiClient.delete).toHaveBeenCalled();
      });
      // The toolbar shows its progress for 1.5 s after a delete.
      await act(() => vi.advanceTimersByTimeAsync(1500));
    } else {
      await user.keyboard("{Escape}");
    }
    await waitFor(() => {
      expect(screen.queryByLabelText(PURGE)).toBeNull();
    });
    await openDialog();
    expect(screen.getByLabelText(PURGE)).not.toBeChecked();
  });
});

describe("bulk start", () => {
  beforeEach(() => {
    vi.mocked(apiClient.post).mockReset();
  });

  // A suspended guest is resumed: a start would boot a suspended container
  // afresh and lose the state it was suspended in.
  it("resumes a suspended guest and starts a stopped one", async () => {
    grantPermissions(...GUEST_ACTION_PERMISSIONS);
    const rows = (["stopped", "suspended"] as const).map((status) => ({
      original: { ...row.original, id: status, type: "ct", status },
    }));
    vi.mocked(apiClient.post).mockResolvedValue({ upid: "", status: "OK" });
    renderWithProviders(<BulkActionToolbar table={tableOf(rows)} />);
    await setupUser().click(
      await screen.findByRole("button", { name: /Start/ }),
    );

    await waitFor(() => {
      expect(vi.mocked(apiClient.post)).toHaveBeenCalledTimes(2);
    });
    for (const [id, action] of [
      ["stopped", "start"],
      ["suspended", "resume"],
    ]) {
      expect(apiClient.post).toHaveBeenCalledWith(
        expect.stringContaining(`/containers/${String(id)}/`),
        { action },
      );
    }
  });

  // Proxmox's own default for parallel jobs: six selected guests start four
  // requests, and the fifth waits for one of them to answer.
  it("never has more than four requests in flight", async () => {
    grantPermissions(...GUEST_ACTION_PERMISSIONS);
    const rows = Array.from({ length: 6 }, (_, i) => ({
      original: { ...row.original, id: `vm-${String(i)}` },
    }));
    const sixRows = tableOf(rows);
    const releases: (() => void)[] = [];
    let inFlight = 0;
    let peak = 0;
    vi.mocked(apiClient.post).mockImplementation(
      () =>
        new Promise((resolve) => {
          peak = Math.max(peak, ++inFlight);
          releases.push(() => {
            inFlight--;
            resolve({ upid: "", status: "OK" });
          });
        }),
    );
    renderWithProviders(<BulkActionToolbar table={sixRows} />);
    await setupUser().click(
      await screen.findByRole("button", { name: /Start/ }),
    );

    await waitFor(() => {
      expect(releases).toHaveLength(4);
    });
    // Each answer lets the next one start.
    for (let i = 0; i < 6; i++) {
      await waitFor(() => {
        expect(releases.length).toBeGreaterThan(i);
      });
      releases[i]?.();
    }
    await waitFor(() => {
      expect(vi.mocked(apiClient.post)).toHaveBeenCalledTimes(6);
    });
    expect(peak).toBe(4);
  });
});
