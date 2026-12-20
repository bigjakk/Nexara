import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { ClusterReplicationTab } from "./ClusterReplicationTab";
import { ReplicationJobsPanel } from "./ReplicationJobsPanel";
import { createTestQueryClient, renderWithProviders } from "@/test/test-utils";
import type { ReplicationJob } from "@/features/replication/api/replication-queries";

vi.mock("@/hooks/useAuth", () => ({
  useAuth: () => ({ canManage: () => true }),
}));
vi.mock("@/hooks/usePermissions", () => ({
  usePermissions: () => ({ hasPermission: () => true }),
}));

const CLUSTER = "cccccccc-0000-0000-0000-000000000003";
const JOBS_PATH = `/api/v1/clusters/${CLUSTER}/replication`;

const JOBS: ReplicationJob[] = [
  {
    id: "101-0",
    type: "local",
    source: "pve-01",
    target: "pve-02",
    guest: 101,
  },
  {
    id: "102-0",
    type: "local",
    source: "pve-01",
    target: "pve-03",
    guest: 102,
  },
];

const NODES = [
  { id: "n1", name: "pve-01", status: "online" },
  { id: "n2", name: "pve-02", status: "online" },
  { id: "n3", name: "pve-03", status: "offline" },
];

/** The jobs the stubbed list returns. */
let served: ReplicationJob[] = JOBS;
let nodesServed: typeof NODES = NODES;

/** What GET …/replication/101-0 answers, in turn; the last one again after. */
let jobReads: ReplicationJob[] = [];

/** Every request other than a GET, as "METHOD path", and its JSON body. */
let writes: string[] = [];
let bodies: unknown[] = [];

/** The answer to a write; ok when unset. */
let writeAnswer: (() => Response) | undefined;

/** Log pages, by the URL that reads them. */
let logPages: Record<string, unknown> = {};

function json(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

/** How many times the job list was read. */
function listReads(): number {
  return vi.mocked(fetch).mock.calls.filter(([input]) => input === JOBS_PATH)
    .length;
}

beforeEach(() => {
  writes = [];
  bodies = [];
  served = JOBS;
  nodesServed = NODES;
  jobReads = [];
  writeAnswer = undefined;
  logPages = {};
  vi.stubGlobal(
    "fetch",
    vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
      const url =
        typeof input === "string"
          ? input
          : input instanceof URL
            ? input.href
            : input.url;
      if (url === "/api/v1/auth/refresh") {
        return Promise.resolve(new Response("{}", { status: 401 }));
      }
      const method = init?.method ?? "GET";
      if (method !== "GET") {
        writes.push(`${method} ${url}`);
        bodies.push(
          typeof init?.body === "string" ? JSON.parse(init.body) : undefined,
        );
        return Promise.resolve(writeAnswer?.() ?? json(200, { status: "ok" }));
      }
      if (url === `${JOBS_PATH}/101-0`) {
        const job = jobReads.length > 1 ? jobReads.shift() : jobReads[0];
        return Promise.resolve(json(200, job));
      }
      if (url in logPages) return Promise.resolve(json(200, logPages[url]));
      const items =
        url === JOBS_PATH
          ? served
          : url === `/api/v1/clusters/${CLUSTER}/nodes`
            ? nodesServed
            : url === `/api/v1/clusters/${CLUSTER}/vms`
              ? [{ vmid: 101, name: "linux01", type: "qemu", node_id: "n1" }]
              : [];
      return Promise.resolve(json(200, { items, total: items.length }));
    }),
  );
});

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

async function openDialog() {
  renderWithProviders(<ClusterReplicationTab clusterId={CLUSTER} />, {
    client: createTestQueryClient({ keepCache: true }),
    router: false,
  });
  const user = userEvent.setup();
  // The second row, so a delete aimed at the first row would show.
  await user.click(
    await screen.findByRole("button", {
      name: "Delete replication job 102-0",
    }),
  );
  const dialog = await screen.findByRole("alertdialog");
  return { user, dialog };
}

describe("ClusterReplicationTab — deleting a job", () => {
  it("asks first, naming the job and what it deletes on the target, and sends nothing yet", async () => {
    const { dialog } = await openDialog();

    expect(
      within(dialog).getByRole("heading", {
        name: "Delete replication job 102-0?",
      }),
    ).toBeInTheDocument();
    // Without keep, Proxmox deletes the replicated volumes on the target.
    expect(dialog).toHaveTextContent(
      "Proxmox deletes the copy of guest 102's disks on pve-03, which cannot be recovered",
    );
    expect(writes).toEqual([]);
  });

  it("sends nothing on Cancel", async () => {
    const { user, dialog } = await openDialog();

    await user.click(within(dialog).getByRole("button", { name: "Cancel" }));
    await waitFor(() => {
      expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
    });
    expect(writes).toEqual([]);
  });

  it("deletes exactly the job it was opened for, once, on Delete", async () => {
    const { user, dialog } = await openDialog();

    await user.click(within(dialog).getByRole("button", { name: "Delete" }));
    await waitFor(() => {
      expect(writes).toEqual([`DELETE ${JOBS_PATH}/102-0`]);
    });
    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
  });
});

describe("ClusterReplicationTab — editing a job", () => {
  const ROW: ReplicationJob = {
    id: "101-0",
    type: "local",
    source: "pve-01",
    target: "pve-02",
    guest: 101,
    rate: "10",
    comment: "older",
  };
  const READ: ReplicationJob = { ...ROW, comment: "hz", digest: "d1" };

  async function openEdit() {
    renderWithProviders(<ClusterReplicationTab clusterId={CLUSTER} />, {
      client: createTestQueryClient({ keepCache: true }),
      router: false,
    });
    const user = userEvent.setup();
    await user.click(
      await screen.findByRole("button", { name: "Edit replication job 101-0" }),
    );
    const dialog = await screen.findByRole("dialog");
    // The form is the fresh read's, not the list row's.
    await within(dialog).findByDisplayValue("hz");
    return { user, dialog };
  }

  it("clears an emptied rate with delete, and sends the read's digest", async () => {
    served = [ROW];
    jobReads = [READ];
    const { user, dialog } = await openEdit();

    await user.clear(within(dialog).getByLabelText(/Rate limit/));
    await user.click(within(dialog).getByRole("button", { name: "Save" }));

    await waitFor(() => {
      expect(writes).toEqual([`PUT ${JOBS_PATH}/101-0`]);
    });
    expect(bodies).toEqual([{ delete: ["rate"], digest: "d1" }]);
  });

  it("offers Reload when Proxmox refuses a stale digest, and starts over from a new read", async () => {
    jobReads = [READ, { ...READ, comment: "changed", digest: "d2" }];
    writeAnswer = () =>
      json(409, {
        error: "conflict",
        message:
          "The cluster's replication jobs changed since this job was read",
      });
    const { user, dialog } = await openEdit();

    const comment = within(dialog).getByLabelText("Comment");
    await user.clear(comment);
    await user.type(comment, "new");
    await user.click(within(dialog).getByRole("button", { name: "Save" }));
    await user.click(
      await within(dialog).findByRole("button", { name: "Reload" }),
    );

    expect(
      await within(dialog).findByDisplayValue("changed"),
    ).toBeInTheDocument();
    expect(within(dialog).queryByText(/changed since/)).not.toBeInTheDocument();
    expect(writes).toHaveLength(1);
  });
});

describe("ClusterReplicationTab — status badge", () => {
  // Proxmox reports run state per node; an unread job must not read "OK".
  it.each([
    [{ fail_count: 3, error: "boom", status_known: true }, "Error (3)"],
    [{ status_known: false }, "Unknown"],
    [{ remove_job: "local", status_known: true }, "Removal scheduled"],
    [
      { disable: 1, fail_count: 3, error: "boom", status_known: true },
      "Disabled",
    ],
  ])("shows %j as %s", async (state, badge) => {
    served = [
      { id: "101-0", type: "local", target: "pve-02", guest: 101, ...state },
    ];
    renderWithProviders(<ClusterReplicationTab clusterId={CLUSTER} />, {
      client: createTestQueryClient({ keepCache: true }),
      router: false,
    });
    expect(await screen.findByText(badge)).toBeInTheDocument();
  });
});

describe("ClusterReplicationTab — run state", () => {
  // 2100-01-01: a next sync still to come whenever the test runs.
  const NEXT = 4102444800;

  // Nothing but a re-read ends Syncing: the list polls while a sync runs (10 s
  // at the default refresh setting) and stops once none does.
  it("re-reads the list while a sync runs, and no longer once it has ended", async () => {
    vi.useFakeTimers({ toFake: ["setInterval", "clearInterval"] });
    const job: ReplicationJob = {
      id: "101-0",
      type: "local",
      target: "pve-02",
      guest: 101,
      status_known: true,
    };
    served = [{ ...job, pid: 4242 }];
    renderWithProviders(<ClusterReplicationTab clusterId={CLUSTER} />, {
      client: createTestQueryClient({ keepCache: true }),
      router: false,
    });
    expect(await screen.findByText("Syncing")).toBeInTheDocument();

    served = [job];
    await act(async () => {
      await vi.advanceTimersByTimeAsync(10_000);
    });
    await waitFor(() => {
      expect(screen.queryByText("Syncing")).not.toBeInTheDocument();
    });
    // The async advance lets each poll's read go out before the next is due.
    const reads = listReads();
    await act(async () => {
      await vi.advanceTimersByTimeAsync(60_000);
    });
    expect(listReads()).toBe(reads);
  });

  // As Proxmox's node view: Last sync reads "syncing" and Status is a spinner.
  it.each<[string, Partial<ReplicationJob>, (row: HTMLElement) => void]>([
    [
      "a sync in progress",
      { pid: 4242, last_sync: 1764199800 },
      (row) => {
        expect(within(row).getByText("Syncing")).toBeInTheDocument();
        expect(
          within(row).getByRole("img", { name: "Syncing" }),
        ).toBeInTheDocument();
      },
    ],
    [
      "when the next sync is due",
      { next_sync: NEXT },
      (row) => {
        expect(row.querySelector("time")?.getAttribute("datetime")).toBe(
          new Date(NEXT * 1000).toISOString(),
        );
      },
    ],
  ])("shows %s", async (_name, state, check) => {
    served = [
      {
        id: "101-0",
        type: "local",
        target: "pve-02",
        guest: 101,
        status_known: true,
        ...state,
      },
    ];
    renderWithProviders(<ClusterReplicationTab clusterId={CLUSTER} />, {
      client: createTestQueryClient({ keepCache: true }),
      router: false,
    });
    const edit = await screen.findByRole("button", {
      name: "Edit replication job 101-0",
    });
    const row = edit.closest("tr");
    expect(row).not.toBeNull();
    if (row) check(row);
  });
});

describe("ClusterReplicationTab — a job's log", () => {
  const LOG = `${JOBS_PATH}/101-0/log?node=pve-01&limit=500`;
  const line = (n: number) => ({ n, t: `line ${String(n)}` });
  // The log on the node that reported the job; a longer one than a page is
  // read again from where its last page starts.
  it.each<[string, Record<string, unknown>, string | RegExp, string | null]>([
    [
      "a short log whole",
      { [LOG]: { items: [line(1), line(2)], total: 2 } },
      "line 1 line 2",
      null,
    ],
    [
      "a long log's last page",
      {
        // Proxmox's whole pages: lines 1 to 500, then 101 to 600.
        [LOG]: {
          items: Array.from({ length: 500 }, (_, i) => line(1 + i)),
          total: 600,
        },
        [`${JOBS_PATH}/101-0/log?node=pve-01&start=100&limit=500`]: {
          items: Array.from({ length: 500 }, (_, i) => line(101 + i)),
          total: 600,
        },
      },
      /^line 101 .* line 600$/,
      "The first 100 lines are not shown.",
    ],
  ])("shows %s", async (_name, pages, shown, cut) => {
    served = [
      {
        id: "101-0",
        type: "local",
        source: "pve-01",
        target: "pve-02",
        guest: 101,
        status_known: true,
      },
    ];
    logPages = pages;
    renderWithProviders(<ClusterReplicationTab clusterId={CLUSTER} />, {
      client: createTestQueryClient({ keepCache: true }),
      router: false,
    });
    const user = userEvent.setup();
    await user.click(
      await screen.findByRole("button", {
        name: "Log of replication job 101-0",
      }),
    );
    const dialog = await screen.findByRole("dialog");
    expect(await within(dialog).findByText(shown)).toBeInTheDocument();
    if (cut === null) {
      expect(within(dialog).queryByText(/not shown/)).not.toBeInTheDocument();
    } else {
      expect(within(dialog).getByText(cut)).toBeInTheDocument();
    }
  });

  it("says a never-run job has no log yet", async () => {
    served = [{ ...(JOBS[0] as ReplicationJob), status_known: true }];
    logPages = {
      [LOG]: {
        items: [{ n: 1, t: "unable to open file - No such file or directory" }],
        total: 1,
      },
    };
    renderWithProviders(<ClusterReplicationTab clusterId={CLUSTER} />, {
      client: createTestQueryClient({ keepCache: true }),
      router: false,
    });
    const user = userEvent.setup();
    await user.click(
      await screen.findByRole("button", {
        name: "Log of replication job 101-0",
      }),
    );
    const dialog = await screen.findByRole("dialog");
    expect(
      await within(dialog).findByText(/has not run on this node/),
    ).toBeInTheDocument();
    expect(within(dialog).queryByText(/rotated/)).toBeNull();
  });

  it("scrolls a log to its end as lines arrive", async () => {
    // jsdom lays nothing out: give the log a height to scroll to.
    vi.spyOn(HTMLElement.prototype, "scrollHeight", "get").mockReturnValue(900);
    served = [{ ...(JOBS[0] as ReplicationJob), status_known: true }];
    logPages = { [LOG]: { items: [line(1), line(2)], total: 2 } };
    renderWithProviders(<ClusterReplicationTab clusterId={CLUSTER} />, {
      client: createTestQueryClient({ keepCache: true }),
      router: false,
    });
    const user = userEvent.setup();
    await user.click(
      await screen.findByRole("button", {
        name: "Log of replication job 101-0",
      }),
    );
    const dialog = await screen.findByRole("dialog");
    const pre = await within(dialog).findByText(/line 1/);
    expect(pre.scrollTop).toBe(900);
    vi.restoreAllMocks();
  });

  // Watching a sync end in its log and closing it shows the job done at once,
  // ahead of the next poll: closing re-reads the list, as Proxmox's does.
  it("re-reads the list as it closes", async () => {
    const job: ReplicationJob = {
      id: "101-0",
      type: "local",
      source: "pve-01",
      target: "pve-02",
      guest: 101,
      status_known: true,
    };
    served = [{ ...job, pid: 4242 }];
    logPages = { [LOG]: { items: [line(1)], total: 1 } };
    renderWithProviders(<ClusterReplicationTab clusterId={CLUSTER} />, {
      client: createTestQueryClient({ keepCache: true }),
      router: false,
    });
    const user = userEvent.setup();
    await user.click(
      await screen.findByRole("button", {
        name: "Log of replication job 101-0",
      }),
    );
    await within(await screen.findByRole("dialog")).findByText("line 1");

    served = [job];
    await user.keyboard("{Escape}");
    await waitFor(() => {
      expect(screen.queryByText("Syncing")).not.toBeInTheDocument();
    });
  });
});

describe("ClusterReplicationTab — creating a job", () => {
  it("numbers past the highest id, offers online non-source targets, and sends disable when off", async () => {
    served = [{ ...(JOBS[0] as ReplicationJob), id: "101-1" }];
    renderWithProviders(<ClusterReplicationTab clusterId={CLUSTER} />, {
      client: createTestQueryClient({ keepCache: true }),
      router: false,
    });
    const user = userEvent.setup();
    await user.click(
      await screen.findByRole("button", { name: /create job/i }),
    );
    const dialog = await screen.findByRole("dialog");
    const [guest, target, enabled] = within(dialog).getAllByRole("combobox");
    await user.click(guest as HTMLElement);
    await user.click(await screen.findByRole("option", { name: /101/ }));
    expect(within(dialog).getByText("Job ID: 101-2")).toBeInTheDocument();
    await user.click(target as HTMLElement);
    expect(screen.queryByRole("option", { name: "pve-01" })).toBeNull();
    expect(screen.queryByRole("option", { name: "pve-03" })).toBeNull();
    await user.click(await screen.findByRole("option", { name: "pve-02" }));
    await user.click(enabled as HTMLElement);
    await user.click(await screen.findByRole("option", { name: "Disabled" }));
    await user.click(within(dialog).getByRole("button", { name: "Create" }));
    await waitFor(() => {
      expect(writes).toEqual([`POST ${JOBS_PATH}`]);
    });
    expect(bodies[0]).toEqual({
      id: "101-2",
      type: "local",
      target: "pve-02",
      disable: 1,
    });
  });
});

describe("ClusterReplicationTab — the schedule simulator inside Add", () => {
  it("does not create the job when Simulate is pressed", async () => {
    renderWithProviders(<ClusterReplicationTab clusterId={CLUSTER} />, {
      client: createTestQueryClient({ keepCache: true }),
      router: false,
    });
    const user = userEvent.setup();
    await user.click(
      await screen.findByRole("button", { name: /create job/i }),
    );
    const dialog = await screen.findByRole("dialog");
    const [guest, target] = within(dialog).getAllByRole("combobox");
    await user.click(guest as HTMLElement);
    await user.click(await screen.findByRole("option", { name: /101/ }));
    await user.click(target as HTMLElement);
    await user.click(await screen.findByRole("option", { name: "pve-02" }));
    await user.click(
      within(dialog).getByRole("button", { name: "Schedule simulator" }),
    );
    const sim = await screen.findByRole("dialog", {
      name: "Schedule simulator",
    });
    await user.click(within(sim).getByRole("button", { name: "Simulate" }));
    expect(writes).toEqual([]);
  });
});

describe("ReplicationJobsPanel — on a guest and on a node", () => {
  it("lists only the guest's jobs and Add fixes the guest", async () => {
    renderWithProviders(
      <ReplicationJobsPanel clusterId={CLUSTER} guest={101} />,
      {
        client: createTestQueryClient({ keepCache: true }),
        router: false,
      },
    );
    const user = userEvent.setup();
    expect(
      await screen.findByRole("button", {
        name: "Delete replication job 101-0",
      }),
    ).toBeInTheDocument();
    expect(
      screen.queryByRole("button", { name: "Delete replication job 102-0" }),
    ).toBeNull();
    await user.click(screen.getByRole("button", { name: /create job/i }));
    const dialog = await screen.findByRole("dialog");
    // The guest is shown, not chosen: only the target is a picker before Enabled.
    expect(within(dialog).getAllByRole("combobox")).toHaveLength(2);
    expect(within(dialog).getByText("Job ID: 101-1")).toBeInTheDocument();
  });

  it("lists the jobs a node sources", async () => {
    served = [
      JOBS[0] as ReplicationJob,
      { ...(JOBS[1] as ReplicationJob), source: "pve-02" },
    ];
    renderWithProviders(
      <ReplicationJobsPanel clusterId={CLUSTER} sourceNode="pve-02" />,
      { client: createTestQueryClient({ keepCache: true }), router: false },
    );
    expect(
      await screen.findByRole("button", {
        name: "Delete replication job 102-0",
      }),
    ).toBeInTheDocument();
    expect(
      screen.queryByRole("button", { name: "Delete replication job 101-0" }),
    ).toBeNull();
  });
});

describe("ReplicationJobsPanel — status and chrome", () => {
  const renderPanel = (props: { guest?: number } = {}) =>
    renderWithProviders(
      <ReplicationJobsPanel clusterId={CLUSTER} {...props} />,
      { client: createTestQueryClient({ keepCache: true }), router: false },
    );

  // Proxmox shows "Removal Scheduled" whatever else holds of the job.
  it.each<[string, Partial<ReplicationJob>]>([
    ["disabled", { disable: 1, status_known: true }],
    ["unreadable", { status_known: false }],
  ])("shows a %s job marked for removal as scheduled", async (_n, extra) => {
    served = [{ ...(JOBS[0] as ReplicationJob), remove_job: "full", ...extra }];
    renderPanel();
    expect(await screen.findByText("Removal scheduled")).toBeInTheDocument();
  });

  it("offers the cluster-wide History only on the cluster's panel", async () => {
    renderPanel();
    await screen.findByText("101-0");
    expect(
      screen.getByRole("button", { name: "History of replication jobs" }),
    ).toBeInTheDocument();
  });

  it("has no cluster-wide History on a guest's panel", async () => {
    renderPanel({ guest: 101 });
    await screen.findByText("101-0");
    expect(
      screen.queryByRole("button", { name: "History of replication jobs" }),
    ).toBeNull();
  });

  it("disables Create job on a single-node cluster", async () => {
    nodesServed = [NODES[0] as (typeof NODES)[number]];
    renderPanel();
    await screen.findByText("101-0");
    await waitFor(() => {
      expect(
        screen.getByRole("button", { name: /create job/i }),
      ).toBeDisabled();
    });
    // The hint sits on a wrapper: a disabled button takes no hover.
    expect(
      screen.getByTitle("Replication needs at least two nodes."),
    ).toBeInTheDocument();
  });
});
