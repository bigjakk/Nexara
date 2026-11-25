import { beforeEach, describe, expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";
import { ApiClientError, apiClient } from "@/lib/api-client";
import { renderWithProviders } from "@/test/test-utils";
import { setupUser } from "@/test/user";
import { grantPermissions } from "@/test/permissions";
import type {
  BackupCoverageEntry,
  GuestPVEArchives,
} from "@/features/backup/types/backup";
import { GuestBackupVerdict } from "./GuestBackupVerdict";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

const NOW = Math.floor(Date.now() / 1000);

// A guest only Proxmox VE backs up: the case the tab read as "no backups".
const ENTRY: BackupCoverageEntry = {
  vmid: 107,
  name: "linux07",
  type: "qemu",
  status: "running",
  cluster_id: "c1",
  cluster_name: "cluster01",
  latest_backup: null,
  backup_count: 0,
  coverage_status: "recent",
  eligibility: "eligible",
  veeam_capable: true,
  veeam: null,
  // Asked and holding nothing: still named as checked.
  veeam_checked: true,
  pve: {
    archive_count: 9,
    latest_archive: NOW - 6 * 3600,
    archive_bytes: 0,
    storages: ["store01"],
  },
  providers: ["pve"],
  protection: "none",
  in_backup_job: true,
  last_run: null,
  failed_runs: 0,
};

const ARCHIVES: GuestPVEArchives = {
  items: [],
  total: 0,
  listings: [
    { storage: "store01", node: "", state: "listed" },
    { storage: "local", node: "pve-01", state: "listed" },
    { storage: "datastore01", node: "", state: "registered_pbs" },
    // Listed, but by a token Proxmox shows no backups: not checked.
    { storage: "store03", node: "", state: "listed", visibility: "none" },
  ].map((l) => ({
    cluster_id: "c1",
    storage_type: "",
    visibility: "all" as const,
    read_node: "",
    error: "",
    listed_at: l.state === "listed" ? "2026-11-24T05:04:00Z" : null,
    checked_at: "",
    ...l,
    state: l.state as GuestPVEArchives["listings"][number]["state"],
  })) as GuestPVEArchives["listings"],
};

function serve(
  storages: object[] = [],
  entry: BackupCoverageEntry = ENTRY,
  jobs: object[] = [],
) {
  vi.mocked(apiClient.list).mockImplementation((path: unknown) => {
    const p = String(path);
    if (p.startsWith("/api/v1/backup-coverage"))
      return Promise.resolve([entry]);
    if (p.includes("/backup-jobs?")) return Promise.resolve(jobs);
    if (p.endsWith("/storage")) return Promise.resolve(storages);
    return Promise.resolve([]);
  });
  vi.mocked(apiClient.get).mockImplementation((path: unknown) =>
    String(path).includes("/backup-archives")
      ? Promise.resolve(ARCHIVES)
      : Promise.reject(new Error(`unexpected GET ${String(path)}`)),
  );
}

describe("GuestBackupVerdict", () => {
  beforeEach(() => {
    grantPermissions("manage:backup");
  });

  // The verdict is the Coverage report's own, asked for this one guest, and
  // names what was checked: a Proxmox VE-only guest is protected.
  it("says a guest Proxmox VE alone backs up is protected, and what was checked", async () => {
    serve();
    renderWithProviders(
      <GuestBackupVerdict
        clusterId="c1"
        vmid={107}
        nodeName="pve-01"
        kind="vm"
      />,
    );
    expect(await screen.findByText("Protected")).toBeInTheDocument();
    expect(screen.getByText("9 restore points")).toBeInTheDocument();
    expect(
      screen.getByText(/newest on Proxmox VE storage/),
    ).toBeInTheDocument();
    expect(
      await screen.findByText(
        "Checked: Proxmox VE storage local (pve-01), store01 · PBS datastore01 · Veeam · could not read store03",
      ),
    ).toBeInTheDocument();
    expect(vi.mocked(apiClient.list)).toHaveBeenCalledWith(
      "/api/v1/backup-coverage?cluster_id=c1&vmid=107",
    );
  });

  // A verdict that could not be worked out says so, rather than vanishing.
  it("says when it could not work out a verdict", async () => {
    serve();
    vi.mocked(apiClient.list).mockRejectedValue(
      new ApiClientError(500, { error: "internal", message: "database down" }),
    );
    renderWithProviders(
      <GuestBackupVerdict
        clusterId="c1"
        vmid={107}
        nodeName="pve-01"
        kind="vm"
      />,
    );
    expect(
      await screen.findByText(/Could not tell whether this guest is backed up/),
    ).toBeInTheDocument();
  });

  // Omitted, vzdump prunes by the storage's retention policy: the dialog always
  // says which, and prunes only when asked.
  it.each([
    [false, false],
    [true, true],
  ])(
    "Back up now with Prune ticked: %s sends remove=%s",
    async (ticked, remove) => {
      serve([
        {
          storage: "store01",
          type: "dir",
          content: "backup",
          active: true,
          enabled: true,
        },
      ]);
      vi.mocked(apiClient.post).mockResolvedValue({ upid: "UPID:pve-01:1" });
      const user = setupUser();
      renderWithProviders(
        <GuestBackupVerdict
          clusterId="c1"
          vmid={101}
          nodeName="pve-01"
          kind="vm"
        />,
      );
      await user.click(
        await screen.findByRole("button", { name: "Back up now" }),
      );
      const prune = await screen.findByRole("checkbox", {
        name: "Prune older backups",
      });
      expect(prune).not.toBeChecked();
      if (ticked) await user.click(prune);
      const start = screen.getByRole("button", { name: "Start backup" });
      await vi.waitFor(() => {
        expect(start).toBeEnabled();
      });
      await user.click(start);
      await vi.waitFor(() => {
        expect(apiClient.post).toHaveBeenCalled();
      });
      expect(vi.mocked(apiClient.post).mock.lastCall?.[1]).toMatchObject({
        storage: "store01",
        remove,
      });
    },
  );

  // The jobs that cover the guest are Proxmox's answer for it; the line names
  // the ones that run, says when only a disabled one or none does, and how its
  // newest runs went.
  it.each([
    {
      name: "in a job that runs",
      jobs: [
        { id: "backup-a", enabled: 1, comment: "Nightly", schedule: "01:00" },
      ],
      entry: {
        last_run: { status: "completed", finished_at: "2026-11-24T01:00:00Z" },
      },
      shown: [/In backup job Nightly/, /Every day at 01:00/, /last run OK/],
    },
    {
      name: "only in a disabled job",
      jobs: [{ id: "backup-b", enabled: 0 }],
      entry: { coverage_status: "none" },
      shown: [/Only in disabled backup job backup-b/],
    },
    {
      name: "in no job, its runs failing",
      jobs: [],
      entry: {
        coverage_status: "stale",
        failed_runs: 3,
        last_run: { status: "failed", finished_at: "2026-11-24T01:00:00Z" },
      },
      shown: [/In no Proxmox VE backup job/, /Last 3 runs failed/],
    },
  ] as const)("$name", async ({ jobs, entry, shown }) => {
    serve([], { ...ENTRY, ...entry }, [...jobs]);
    renderWithProviders(
      <GuestBackupVerdict
        clusterId="c1"
        vmid={107}
        nodeName="pve-01"
        kind="vm"
      />,
    );
    for (const text of shown) {
      expect(await screen.findByText(text)).toBeInTheDocument();
    }
    expect(vi.mocked(apiClient.list)).toHaveBeenCalledWith(
      "/api/v1/clusters/c1/backup-jobs?vmid=107",
    );
  });
});
