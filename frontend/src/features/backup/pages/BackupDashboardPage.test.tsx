import { beforeEach, describe, expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";
import { createTestQueryClient, renderWithProviders } from "@/test/test-utils";
import { setupUser } from "@/test/user";
import { ApiClientError, apiClient } from "@/lib/api-client";
import { useAuthStore } from "@/stores/auth-store";
import type { PBSServer } from "../types/backup";
import { BackupDashboardPage } from "./BackupDashboardPage";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

const VIEW = ["view:pbs", "view:backup"];
const MANAGE = [
  ...VIEW,
  "manage:pbs",
  "delete:pbs",
  "manage:backup",
  "delete:backup",
];

function pbsServer(clusterId: string | null): PBSServer {
  return {
    id: "p1",
    name: "pbs01",
    api_url: "https://192.0.2.20:8007",
    token_id: "nexara@pbs!nexara",
    tls_fingerprint: "",
    cluster_id: clusterId,
    created_at: "",
    updated_at: "",
  };
}

const JOB = {
  id: "row-1",
  pbs_server_id: "p1",
  job_id: "job01",
  store: "datastore01",
  last_run_state: "ok",
  config: {},
};
// One of each row the server's tabs list.
const LISTS: Record<string, unknown[]> = {
  snapshots: [
    {
      id: "snap-1",
      pbs_server_id: "p1",
      datastore: "datastore01",
      backup_type: "vm",
      backup_id: "121",
      backup_time: 1700000000,
      size: 1024,
      verified: false,
      protected: false,
      comment: "",
      owner: "",
    },
  ],
  "sync-jobs": [JOB],
  "verify-jobs": [JOB],
  "prune-jobs": [{ id: "prune01", store: "datastore01", schedule: "daily" }],
};

const reachable = () =>
  Promise.resolve([{ store: "datastore01", total: 100, used: 10, avail: 90 }]);
const notFound = () =>
  Promise.reject(
    new ApiClientError(404, { error: "not_found", message: "Not found" }),
  );

// The page on these PBS servers, whose datastore status answers `status`, for
// a role with these grants (the global ones install-wide), turned to the PBS
// tab: it opens on Proxmox VE.
async function mountPage(
  servers: PBSServer[],
  permissions: string[],
  globalPermissions: string[],
  status: () => Promise<unknown[]> = reachable,
  // The app keeps what a query read, so a server visited before answers at once.
  keepCache = false,
  url = "/backup",
) {
  useAuthStore.setState({ user: null, permissions, globalPermissions });
  vi.mocked(apiClient.list).mockImplementation((path: unknown) => {
    const p = String(path);
    if (p === "/api/v1/pbs-servers") return Promise.resolve(servers);
    if (p.endsWith("/datastores/status")) return status();
    const list = /^\/api\/v1\/pbs-servers\/p1\/([a-z-]+)/.exec(p)?.[1];
    return Promise.resolve(LISTS[list ?? ""] ?? []);
  });
  vi.mocked(apiClient.get).mockRejectedValue(new Error("not stubbed"));
  renderWithProviders(<BackupDashboardPage />, {
    client: createTestQueryClient({ keepCache }),
    router: { initialEntries: [url] },
  });
  // A url that names the provider is already on it.
  if (!url.includes("provider=pbs")) {
    await setupUser().click(
      screen.getByRole("tab", { name: /Proxmox Backup Server/ }),
    );
  }
}

beforeEach(() => {
  vi.clearAllMocks();
});

describe("BackupDashboardPage", () => {
  // The provider and the server are in the URL, so the server page's crumb
  // lands on its own server, and the header links to that page.
  it("opens the server ?server= names and links to its page", async () => {
    const second = { ...pbsServer(null), id: "p2", name: "pbs02" };
    await mountPage(
      [pbsServer(null), second],
      VIEW,
      VIEW,
      reachable,
      false,
      "/backup?provider=pbs&server=p2",
    );

    expect(
      await screen.findByRole("link", { name: "Open server page" }),
    ).toHaveAttribute("href", "/backup/pbs/p2");
    expect(screen.getByRole("link", { name: "pbs02" })).toHaveAttribute(
      "href",
      "/backup/pbs/p2",
    );
  });

  // A PBS server's routes take their grant on the cluster it is attached to,
  // and install-wide when it is standalone: every tab's server-scoped controls
  // follow that rule.
  it.each<[string, string[], string[], string | null, boolean]>([
    ["a viewer", VIEW, VIEW, "c1", false],
    ["a cluster's manager, on its server", MANAGE, VIEW, "c1", true],
    ["a cluster's manager, on a standalone server", MANAGE, VIEW, null, false],
    [
      "an install-wide manager, on a standalone one",
      MANAGE,
      MANAGE,
      null,
      true,
    ],
  ])(
    "offers a server's actions to %s by its scope",
    async (_, permissions, globalPermissions, clusterId, offered) => {
      const user = setupUser();
      await mountPage([pbsServer(clusterId)], permissions, globalPermissions);

      expect(
        await screen.findByRole("tab", { name: /^Snapshots/ }),
      ).toBeInTheDocument();
      // A role that may not edit the server reads its settings instead.
      expect(
        screen.queryByRole("button", { name: "Configuration" }) !== null,
      ).toBe(!offered);
      // Each tab, its buttons, and whether it holds a job table: one keeps no
      // empty Actions column when none is offered (these jobs have no log).
      const tabs: [RegExp | null, string[], boolean][] = [
        [null, ["Edit", "More actions for pbs01", "Run GC", "Prune"], false],
        [/^Snapshots/, ["Protect", "Delete"], false],
        [/^Replication/, ["Run sync job job01"], true],
        [
          /^Verification/,
          [
            "Add verify job",
            "Run verify job job01",
            "Edit verify job job01",
            "Remove verify job job01",
          ],
          true,
        ],
        [
          /^Prune \(/,
          [
            "Add prune job",
            "Run prune job prune01",
            "Edit prune job prune01",
            "Remove prune job prune01",
          ],
          true,
        ],
      ];
      for (const [tab, names, jobTable] of tabs) {
        if (tab !== null) {
          await user.click(screen.getByRole("tab", { name: tab }));
        }
        for (const name of names) {
          expect(screen.queryByRole("button", { name }) !== null, name).toBe(
            offered,
          );
        }
        if (jobTable) {
          expect(
            screen.queryByRole("columnheader", { name: "Actions" }) !== null,
            String(tab),
          ).toBe(offered);
        }
      }
    },
  );

  // A prune job deletes backups, on its schedule or when run, so the Prune
  // tab offers its writes to delete:backup alone, as the server holds them.
  it("offers a manager without delete:backup no prune job writes", async () => {
    const user = setupUser();
    const manage = [...VIEW, "manage:pbs", "manage:backup"];
    await mountPage([pbsServer("c1")], manage, VIEW);

    await user.click(await screen.findByRole("tab", { name: /^Prune \(/ }));
    for (const name of [
      "Add prune job",
      "Run prune job prune01",
      "Edit prune job prune01",
    ]) {
      expect(screen.queryByRole("button", { name }), name).toBeNull();
    }
  });

  // A viewer may still open a job's last log, so a job table with one keeps
  // its Actions column.
  it.each<[RegExp, string, string]>([
    [/^Replication/, "sync-jobs", "Show the last run of job01"],
    [/^Verification/, "verify-jobs", "Show the log of verify job job01"],
    [/^Prune \(/, "prune-jobs", "Show the log of prune job prune01"],
  ])("offers a viewer a job's log on %s", async (tab, list, log) => {
    const jobs = LISTS[list] ?? [];
    const upid =
      "UPID:pbs-01:0000ABCD:00012345:00000000:66F00000:syncjob:datastore01:alice@pbs:";
    LISTS[list] = jobs.map((job) => ({
      ...(job as object),
      last_run_upid: upid,
      "last-run-upid": upid,
    }));
    try {
      const user = setupUser();
      await mountPage([pbsServer("c1")], VIEW, VIEW);
      await user.click(await screen.findByRole("tab", { name: tab }));
      expect(screen.getByRole("button", { name: log })).toBeInTheDocument();
    } finally {
      LISTS[list] = jobs;
    }
  });

  // Its settings are view:pbs's to read: Configuration opens them read-only.
  it("opens a server's settings read-only to a viewer", async () => {
    const user = setupUser();
    await mountPage([pbsServer("c1")], VIEW, VIEW);

    await user.click(
      await screen.findByRole("button", { name: "Configuration" }),
    );
    expect(
      await screen.findByRole("dialog", { name: "PBS server" }),
    ).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /save changes/i })).toBeNull();
    expect(screen.getByLabelText(/api token id/i)).toBeDisabled();
  });

  // Only a role that may act on it is told to: register a server, or check
  // an unreachable one's credentials.
  it.each<
    [string, PBSServer[], string[], () => Promise<unknown[]>, RegExp, RegExp]
  >([
    [
      "no server, to a role that may add one",
      [],
      MANAGE,
      reachable,
      /^Register a Proxmox Backup Server/,
      /has been added yet/,
    ],
    [
      "no server, to a viewer",
      [],
      VIEW,
      reachable,
      /has been added yet/,
      /^Register a Proxmox Backup Server/,
    ],
    [
      "an unreachable server, to its manager",
      [pbsServer("c1")],
      MANAGE,
      notFound,
      /Check credentials and connectivity/,
      /^Could not connect to the PBS server\.$/,
    ],
    [
      "an unreachable server, to a viewer",
      [pbsServer("c1")],
      VIEW,
      notFound,
      /^Could not connect to the PBS server\.$/,
      /Check credentials and connectivity/,
    ],
  ])(
    "says what to do for %s",
    async (_, servers, grants, status, shown, hidden) => {
      await mountPage(servers, grants, grants, status);

      expect(await screen.findByText(shown)).toBeInTheDocument();
      expect(screen.queryByText(hidden)).toBeNull();
    },
  );

  // A failed read whose probe says PBS refused the token is said in the page's
  // words for the probe's code, not in the server's message (probeMessage).
  it("says why PBS refused the token in its own words", async () => {
    const refused = () =>
      Promise.reject(
        new ApiClientError(403, {
          error: "forbidden",
          message: "Proxmox API permission denied",
        }),
      );
    const probe = {
      reachable: true,
      authenticated: false,
      version: "",
      code: "token_refused",
      message: "server wording",
      needs: [],
    };
    const url = "/backup?provider=pbs";
    await mountPage([pbsServer("c1")], VIEW, VIEW, refused, false, url);
    // Answered before the page renders again, which the probe comes after.
    vi.mocked(apiClient.get).mockImplementation((path: unknown) =>
      String(path).endsWith("/permissions")
        ? Promise.resolve(probe)
        : Promise.reject(new Error("not stubbed")),
    );

    expect(
      await screen.findByText("PBS refused the token: check its secret."),
    ).toBeInTheDocument();
    expect(screen.queryByText(/server wording/)).toBeNull();
  });

  // Proxmox VE's own backups come first, as every install has them, and the
  // backup jobs live there: they write to any storage, PBS included.
  it("opens on Proxmox VE, whose Schedules lists the cluster's backup jobs", async () => {
    const user = setupUser();
    useAuthStore.setState({
      user: null,
      permissions: VIEW,
      globalPermissions: VIEW,
    });
    vi.mocked(apiClient.list).mockImplementation((path: unknown) => {
      const p = String(path);
      if (p === "/api/v1/clusters") {
        return Promise.resolve([{ id: "c1", name: "cluster01" }]);
      }
      if (p === "/api/v1/clusters/c1/backup-jobs") {
        return Promise.resolve([
          {
            id: "backup-1a2b3c4d",
            schedule: "01:00",
            storage: "store01",
            enabled: 1,
            all: 1,
          },
        ]);
      }
      return Promise.resolve([]);
    });
    vi.mocked(apiClient.get).mockRejectedValue(new Error("not stubbed"));
    renderWithProviders(<BackupDashboardPage />);

    expect(screen.getByRole("tab", { name: /Proxmox VE/ })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    await user.click(await screen.findByRole("tab", { name: /^Schedules/ }));
    expect(await screen.findByText("store01")).toBeInTheDocument();
  });
});

// The Tasks screen keeps its filters and offset in its own state, so it must
// not outlive a switch of server: one server's datastore name is not another's.
it("starts the Tasks screen afresh when another PBS server is picked", async () => {
  const user = setupUser();
  await mountPage(
    [pbsServer(null), { ...pbsServer(null), id: "p2", name: "pbs02" }],
    MANAGE,
    MANAGE,
    reachable,
    true,
  );
  vi.mocked(apiClient.page).mockResolvedValue({ items: [], total: 0 });

  // Visit pbs02 first, so its datastore status is cached and a later switch to
  // it does not unmount the tabs (which would hide the stale state).
  await user.click(await screen.findByRole("button", { name: "pbs02" }));
  await screen.findByRole("tab", { name: /^Snapshots/ });
  await user.click(screen.getByRole("button", { name: "pbs01" }));
  await user.click(await screen.findByRole("tab", { name: /^Tasks/ }));
  await user.selectOptions(
    await screen.findByLabelText("Datastore"),
    "datastore01",
  );
  await user.click(screen.getByRole("button", { name: "pbs02" }));

  await vi.waitFor(() => {
    const last = String(vi.mocked(apiClient.page).mock.calls.at(-1)?.[0]);
    expect(last).toContain("/pbs-servers/p2/tasks");
    expect(last).not.toContain("store=");
  });
});

// The list asks PBS for the newest 50 only, so a full list is "50+", not a count.
it("labels a full task list 50+ on the Tasks tab", async () => {
  LISTS["tasks"] = Array.from({ length: 50 }, (_, i) => ({
    upid: `upid${String(i)}`,
  }));
  try {
    await mountPage([pbsServer(null)], MANAGE, MANAGE);
    expect(
      await screen.findByRole("tab", { name: "Tasks (50+)" }),
    ).toBeInTheDocument();
  } finally {
    delete LISTS["tasks"];
  }
});
