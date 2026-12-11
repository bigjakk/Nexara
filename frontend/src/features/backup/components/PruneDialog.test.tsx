import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, screen, waitFor } from "@testing-library/react";
import { renderWithProviders } from "@/test/test-utils";
import { grantPermissions } from "@/test/permissions";
import { fill, setupUser } from "@/test/user";
import { apiClient } from "@/lib/api-client";
import { PruneDialog } from "./PruneDialog";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);
vi.mock("sonner", async () => (await import("@/test/mocks")).sonnerMock());

const snap = (id: string, time: number) => ({
  ns: "",
  backup_type: "vm",
  backup_id: id,
  backup_time: time,
});

beforeEach(() => {
  vi.clearAllMocks();
  grantPermissions("manage:backup", "delete:backup");
  vi.mocked(apiClient.list).mockResolvedValue([
    snap("100", 1),
    snap("100", 2),
    snap("101", 1),
  ]);
  vi.mocked(apiClient.post).mockResolvedValue({
    items: [
      {
        "backup-type": "vm",
        "backup-id": "100",
        "backup-time": 1,
        keep: false,
      },
      { "backup-type": "vm", "backup-id": "100", "backup-time": 2, keep: true },
    ],
    total: 2,
  });
});

// PBS prunes one group at a time and requires its type and id, so the dialog
// must send a picked group; and Remove must never send values the preview
// did not show.
describe("PruneDialog", () => {
  it("previews the picked group and drops the preview when a count changes", async () => {
    const user = setupUser();
    renderWithProviders(<PruneDialog pbsId="pbs-1" store="datastore01" />);
    await user.click(screen.getByRole("button", { name: "Prune" }));

    await screen.findByRole("option", { name: "vm/100 (2)" });
    fill(screen.getByLabelText("Backup group"), "vm/100");
    fill(screen.getByLabelText("Keep last"), "1");
    await user.click(screen.getByRole("button", { name: "Preview" }));

    await waitFor(() => {
      expect(apiClient.post).toHaveBeenCalledWith(
        "/api/v1/pbs-servers/pbs-1/datastores/datastore01/prune",
        expect.objectContaining({
          backup_type: "vm",
          backup_id: "100",
          dry_run: true,
          keep_last: 1,
        }),
      );
    });
    expect(
      await screen.findByRole("button", { name: "Remove 1 snapshots" }),
    ).toBeEnabled();

    fill(screen.getByLabelText("Keep last"), "2");
    expect(
      screen.queryByRole("button", { name: /^Remove/ }),
    ).not.toBeInTheDocument();
  });

  // i18next takes an `ns` option for the key's own namespace, so a group's
  // namespace passed as one printed the key instead of the group.
  it("names a group's namespace in its option", async () => {
    vi.mocked(apiClient.list).mockResolvedValue([
      { ...snap("100", 1), ns: "ns01" },
    ]);
    const user = setupUser();
    renderWithProviders(<PruneDialog pbsId="pbs-1" store="datastore01" />);
    await user.click(screen.getByRole("button", { name: "Prune" }));
    expect(
      await screen.findByRole("option", { name: "vm/100 in ns01 (1)" }),
    ).toBeInTheDocument();
  });

  // A real prune takes delete:backup, a preview manage:backup (operator decision 4).
  it("previews but offers no Remove without delete:backup", async () => {
    grantPermissions("manage:backup");
    const user = setupUser();
    renderWithProviders(<PruneDialog pbsId="pbs-1" store="datastore01" />);
    await user.click(screen.getByRole("button", { name: "Prune" }));
    await screen.findByRole("option", { name: "vm/100 (2)" });
    fill(screen.getByLabelText("Backup group"), "vm/100");
    fill(screen.getByLabelText("Keep last"), "1");
    await user.click(screen.getByRole("button", { name: "Preview" }));

    expect(
      await screen.findByRole("button", { name: "Remove 1 snapshots" }),
    ).toBeDisabled();
    expect(
      screen.getByText(/needs the delete:backup permission/),
    ).toBeVisible();
  });

  // A preview answered after the group changed must not offer Remove: Remove
  // would delete a group the operator never previewed.
  it("drops a preview answered after the group changed", async () => {
    const user = setupUser();
    let answer: (v: unknown) => void = () => undefined;
    vi.mocked(apiClient.post).mockReturnValueOnce(
      new Promise((resolve) => {
        answer = resolve;
      }),
    );
    renderWithProviders(<PruneDialog pbsId="pbs-1" store="datastore01" />);
    await user.click(screen.getByRole("button", { name: "Prune" }));
    await screen.findByRole("option", { name: "vm/100 (2)" });
    fill(screen.getByLabelText("Backup group"), "vm/100");
    fill(screen.getByLabelText("Keep last"), "1");
    await user.click(screen.getByRole("button", { name: "Preview" }));

    const select = screen.getByLabelText("Backup group");
    await waitFor(() => {
      expect(select).toBeDisabled();
    });
    fireEvent.change(select, { target: { value: "vm/101" } });
    answer({
      items: [
        {
          "backup-type": "vm",
          "backup-id": "100",
          "backup-time": 1,
          keep: false,
        },
      ],
      total: 1,
    });

    await waitFor(() => {
      expect(screen.getByRole("button", { name: "Preview" })).toBeEnabled();
    });
    expect(
      screen.queryByRole("button", { name: /^Remove/ }),
    ).not.toBeInTheDocument();
  });
});

describe("PruneDialog while the groups are unknown", () => {
  // A row's group the snapshot list lacks is still previewable, and the picker
  // does not claim "no backup groups" while the list loads.
  it("previews a row's uncached group and says loading, not empty", async () => {
    vi.mocked(apiClient.list).mockResolvedValue([]);
    const user = setupUser();
    renderWithProviders(
      <PruneDialog
        pbsId="pbs-1"
        store="datastore01"
        group={{ ns: "", backup_type: "vm", backup_id: "100" }}
      />,
    );
    expect(
      screen.queryByRole("option", {
        name: "This datastore has no backup groups.",
      }),
    ).not.toBeInTheDocument();
    await screen.findByRole("option", { name: "vm/100" });
    await user.click(screen.getByRole("button", { name: "Preview" }));
    await waitFor(() => {
      expect(apiClient.post).toHaveBeenCalledWith(
        "/api/v1/pbs-servers/pbs-1/datastores/datastore01/prune",
        expect.objectContaining({ backup_type: "vm", backup_id: "100" }),
      );
    });
  });

  // No preset: the first option says Loading while the list is read, and that it
  // failed when it is, never "no backup groups".
  it.each<[string, () => Promise<unknown[]>, string]>([
    ["loading", () => new Promise(() => undefined), "Loading..."],
    [
      "failed",
      () => Promise.reject(new Error("down")),
      "The backup groups could not be read.",
    ],
  ])("says %s instead of no backup groups", async (_, read, text) => {
    vi.mocked(apiClient.list).mockImplementation(read);
    const user = setupUser();
    renderWithProviders(<PruneDialog pbsId="pbs-1" store="datastore01" />);
    await user.click(screen.getByRole("button", { name: "Prune" }));
    expect(await screen.findByRole("option", { name: text })).toBeVisible();
  });
});
