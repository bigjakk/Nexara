import { beforeEach, describe, expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";
import { ApiClientError, apiClient } from "@/lib/api-client";
import { renderWithProviders } from "@/test/test-utils";
import { setupUser } from "@/test/user";
import { grantPermissions } from "@/test/permissions";
import type {
  BackupCoverageEntry,
  BackupDefaults,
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
  defaults: BackupDefaults = {},
) {
  vi.mocked(apiClient.list).mockImplementation((path: unknown) => {
    const p = String(path);
    if (p.startsWith("/api/v1/backup-coverage"))
      return Promise.resolve([entry]);
    if (p.includes("/backup-jobs?")) return Promise.resolve(jobs);
    if (p.endsWith("/storage")) return Promise.resolve(storages);
    return Promise.resolve([]);
  });
  vi.mocked(apiClient.get).mockImplementation((path: unknown) => {
    const p = String(path);
    if (p.includes("/backup-archives")) return Promise.resolve(ARCHIVES);
    if (p.includes("/backup/defaults?")) return Promise.resolve(defaults);
    return Promise.reject(new Error(`unexpected GET ${p}`));
  });
}

// Opens Back up now on the guest's verdict panel and returns its Start button.
async function openBackupNow(kind: "vm" | "ct") {
  const user = setupUser();
  renderWithProviders(
    <GuestBackupVerdict
      clusterId="c1"
      vmid={101}
      nodeName="pve-01"
      kind={kind}
    />,
  );
  await user.click(await screen.findByRole("button", { name: "Back up now" }));
  const start = screen.getByRole("button", { name: "Start backup" });
  return { user, start };
}

// The body of the Back up now that Start sends.
async function sentBackup(
  user: ReturnType<typeof setupUser>,
  start: HTMLElement,
) {
  await vi.waitFor(() => {
    expect(start).toBeEnabled();
  });
  vi.mocked(apiClient.post).mockClear();
  vi.mocked(apiClient.post).mockResolvedValue({ upid: "UPID:pve-01:1" });
  await user.click(start);
  await vi.waitFor(() => {
    expect(apiClient.post).toHaveBeenCalled();
  });
  return vi.mocked(apiClient.post).mock.lastCall?.[1];
}

describe("GuestBackupVerdict", () => {
  beforeEach(() => {
    grantPermissions("manage:backup", "delete:backup");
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
  // sends remove, and offers Prune, with the counts, only for a storage that
  // keeps some backups and not all, as Proxmox's window does.
  it.each([
    { retention: "keep-last=3,keep-daily=7", tick: false, remove: false },
    { retention: "keep-last=3,keep-daily=7", tick: true, remove: true },
    { retention: "keep-all=1", tick: false, remove: false },
  ])(
    "a storage keeping $retention, Prune ticked $tick: remove=$remove",
    async ({ retention, tick, remove }) => {
      serve(
        [
          {
            storage: "store01",
            type: "dir",
            content: "backup",
            active: true,
            enabled: true,
          },
        ],
        ENTRY,
        [],
        { "prune-backups": retention },
      );
      const { user, start } = await openBackupNow("vm");
      await vi.waitFor(() => {
        expect(start).toBeEnabled();
      });
      const prune = screen.queryByRole("checkbox", {
        name: "Prune older backups",
      });
      if (retention === "keep-all=1") {
        expect(prune).not.toBeInTheDocument();
      } else {
        expect(prune).not.toBeChecked();
        expect(
          screen.getByText(/The storage keeps last 3, daily 7\./),
        ).toBeInTheDocument();
        if (tick && prune) await user.click(prune);
      }
      expect(await sentBackup(user, start)).toMatchObject({
        storage: "store01",
        remove,
      });
    },
  );

  // Pruning needs delete:backup, so without it Prune is not offered and remove is false.
  it("hides Prune from a caller without delete:backup", async () => {
    grantPermissions("manage:backup");
    serve(
      [
        {
          storage: "store01",
          type: "dir",
          content: "backup",
          active: true,
          enabled: true,
        },
      ],
      ENTRY,
      [],
      { "prune-backups": "keep-last=3" },
    );
    const { user, start } = await openBackupNow("vm");
    await vi.waitFor(() => {
      expect(start).toBeEnabled();
    });
    expect(
      screen.queryByRole("checkbox", { name: "Prune older backups" }),
    ).not.toBeInTheDocument();
    expect(await sentBackup(user, start)).toMatchObject({ remove: false });
  });

  // A container going to PBS gets Proxmox's own options: Protected, change
  // detection (a container to PBS only) and the {{guestname}} notes default,
  // and no compression, which PBS does itself.
  it("sends a container's Protected, change detection and notes to PBS", async () => {
    serve([
      {
        storage: "store02",
        type: "pbs",
        content: "backup",
        active: true,
        enabled: true,
      },
    ]);
    const { user, start } = await openBackupNow("ct");
    await user.click(screen.getByRole("checkbox", { name: "Protected" }));
    await user.selectOptions(
      await screen.findByLabelText("PBS change detection"),
      "metadata",
    );
    const body = await sentBackup(user, start);
    expect(body).toMatchObject({
      storage: "store02",
      protected: true,
      "pbs-change-detection-mode": "metadata",
      "notes-template": "{{guestname}}",
      "notification-mode": "notification-system",
    });
    expect(body).not.toHaveProperty("compress");
  });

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
