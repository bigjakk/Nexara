import { describe, it, expect, vi, beforeEach } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { renderWithProviders } from "@/test/test-utils";
import { SHOW_MORE_FIRST } from "@/hooks/useShowMore";
import { apiClient, ApiClientError } from "@/lib/api-client";
import { VeeamProtectionCard } from "./VeeamProtectionCard";
import type {
  VeeamGuestProtection,
  VeeamGuestRestorePoint,
} from "@/features/backup/types/backup";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

const mockedGet = vi.mocked(apiClient.get);

const CLUSTER = "c0000000-0000-4000-8000-000000000001";
const VM = "d0000000-0000-4000-8000-000000000001";

function protection(
  over: Partial<VeeamGuestProtection> = {},
): VeeamGuestProtection {
  return {
    protected: true,
    latest_restore_point: "2026-08-27T02:00:00Z",
    malware_status: "Clean",
    object_count: 2,
    restore_point_count: 29,
    restore_point_bytes: 53687091200,
    match_method: "smbios",
    last_run_failed: false,
    restore_points: [],
    ...over,
  };
}

function point(
  i: number,
  over: Partial<VeeamGuestRestorePoint> = {},
): VeeamGuestRestorePoint {
  return {
    id: `rp${String(i)}`,
    veeam_id: `v${String(i)}`,
    name: "linux03",
    point_type: "Increment",
    malware_status: "Clean",
    guest_os_family: "Linux",
    creation_time: `2026-08-${String(27 - i)}T02:00:00Z`,
    size_bytes: 1024,
    supports_flr: true,
    object_name: "linux03",
    backup_name: "Daily-Backup-Win",
    repository_name: "repo-nas-01",
    ...over,
  };
}

describe("VeeamProtectionCard", () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it("renders nothing when Veeam has never seen the guest", async () => {
    mockedGet.mockResolvedValue(
      protection({ object_count: 0, protected: false }),
    );
    const { container } = renderWithProviders(
      <VeeamProtectionCard clusterId={CLUSTER} vmId={VM} />,
    );

    // Not "unprotected" — Veeam simply has nothing to say. Whether the guest
    // SHOULD be backed up is the coverage report's question, and implying a
    // verdict here would put an empty card on every guest in a PBS-only
    // estate.
    await waitFor(() => {
      expect(container).toBeEmptyDOMElement();
    });
  });

  it("renders nothing for a viewer without Veeam access", async () => {
    mockedGet.mockRejectedValue(
      new ApiClientError(403, {
        error: "forbidden",
        message: "Insufficient permissions",
      }),
    );
    const { container } = renderWithProviders(
      <VeeamProtectionCard clusterId={CLUSTER} vmId={VM} />,
    );

    await waitFor(() => {
      expect(container).toBeEmptyDOMElement();
    });
  });

  it("flags a name match as the guess it is", async () => {
    mockedGet.mockResolvedValue(protection({ match_method: "name" }));
    renderWithProviders(<VeeamProtectionCard clusterId={CLUSTER} vmId={VM} />);

    // A rebuilt host reuses its name, so the backup behind a name match may be
    // of the machine it replaced. Presenting it identically to a verified
    // match is the single most misleading thing this card could do.
    expect(await screen.findByText(/name match/i)).toBeInTheDocument();
  });

  it("does not flag a verified SMBIOS match", async () => {
    mockedGet.mockResolvedValue(protection({ match_method: "smbios" }));
    renderWithProviders(<VeeamProtectionCard clusterId={CLUSTER} vmId={VM} />);

    expect(await screen.findByText(/verified match/i)).toBeInTheDocument();
    expect(screen.queryByText(/name match/i)).not.toBeInTheDocument();
  });

  it("distinguishes 'knows the guest, holds nothing' from protected", async () => {
    mockedGet.mockResolvedValue(
      protection({
        protected: false,
        restore_point_count: 0,
        latest_restore_point: null,
      }),
    );
    renderWithProviders(<VeeamProtectionCard clusterId={CLUSTER} vmId={VM} />);

    // The worst state there is, and the one most easily mistaken for healthy:
    // the backup object still exists, so a naive check sees a guest Veeam
    // "covers".
    // Two matches by design — the badge and the explanation beneath it — and
    // both matter: the badge is what a scanning eye catches, the sentence is
    // what tells an operator the backup object still exists.
    expect(await screen.findByText("No restore points")).toBeInTheDocument();
    expect(screen.getByText(/every one has been pruned/i)).toBeInTheDocument();
  });

  it("folds a long history, and says what the server held back once opened", async () => {
    const fetched = SHOW_MORE_FIRST + 2;
    mockedGet.mockResolvedValue(
      protection({
        restore_point_count: 30,
        restore_points: Array.from({ length: fetched }, (_, i) => point(i)),
      }),
    );
    renderWithProviders(<VeeamProtectionCard clusterId={CLUSTER} vmId={VM} />);

    // Folded, the toggle says there is more; opened, the note says the server
    // sent only the newest of them.
    const more = await screen.findByRole("button", { name: "Show 2 more" });
    expect(screen.getAllByRole("row")).toHaveLength(SHOW_MORE_FIRST + 1);
    expect(screen.queryByText(/Showing the newest/)).toBeNull();
    await userEvent.click(more);
    expect(
      screen.getByText(`Showing the newest ${String(fetched)} of 30.`),
    ).toBeInTheDocument();
  });

  // A guest in a job and in a backup copy of it has two points per run with
  // the same time; the backup they sit in is what tells them apart.
  it("names the backup each restore point is in", async () => {
    mockedGet.mockResolvedValue(
      protection({
        restore_points: [
          point(0),
          point(1, {
            creation_time: point(0).creation_time,
            backup_name: "Backup-Copy-01",
            repository_name: "example-bucket",
          }),
        ],
      }),
    );
    renderWithProviders(<VeeamProtectionCard clusterId={CLUSTER} vmId={VM} />);

    expect(await screen.findByText("Daily-Backup-Win")).toBeInTheDocument();
    expect(screen.getByText("Backup-Copy-01").closest("td")).toHaveTextContent(
      "Backup-Copy-01 on example-bucket",
    );
  });

  it("surfaces a malware verdict on the newest point", async () => {
    mockedGet.mockResolvedValue(protection({ malware_status: "Suspicious" }));
    renderWithProviders(<VeeamProtectionCard clusterId={CLUSTER} vmId={VM} />);

    expect(await screen.findByText("Suspicious")).toBeInTheDocument();
  });
});
