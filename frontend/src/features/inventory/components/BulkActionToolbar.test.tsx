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
const table = {
  getFilteredSelectedRowModel: () => ({ rows: [row] }),
  resetRowSelection: vi.fn(),
} as unknown as Table<InventoryRow>;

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
