import { describe, it, expect, beforeEach, afterEach, vi } from "vitest";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClientProvider } from "@tanstack/react-query";
import { toast } from "sonner";
import { queryClient } from "@/lib/query-client";
import { signInAsAdmin, signOutForGood } from "@/test/late-toast-sessions";
import { useAuthStore } from "@/stores/auth-store";
import { BackupJobTable } from "./BackupJobTable";
import type { BackupJob } from "../types/backup";

// The app's mutation-error net (lib/query-client.ts) toasts through sonner too,
// so this one mock sees every toast a run can raise.
vi.mock("sonner", async () => (await import("@/test/mocks")).sonnerMock());

const CLUSTER = "c1";
const JOB_ID = "backup-1a2b3c4d";
const RUN_PATH = `POST /api/v1/clusters/${CLUSTER}/backup-jobs/${JOB_ID}/run`;
const UPID_01 = "UPID:pve-01:0000A1B2:00C0FFEE:66F1A2B3:vzdump::user@pam!test:";
const UPID_02 =
  "UPID:pve-02:0000B3C4:00BADA55:66F1A2B4:vzdump:101:user@pam!test:";

/** Every request the table sent, as "METHOD path" — the auth refresh aside. */
let sent: string[] = [];

function jsonResponse(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

/** Answers every request with `answer`, recording it first. */
function stubFetchWith(answer: () => Promise<Response>) {
  vi.stubGlobal(
    "fetch",
    vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
      const url =
        typeof input === "string"
          ? input
          : input instanceof URL
            ? input.href
            : input.url;
      // Signed in by beforeEach, so no request refreshes. A refresh that failed
      // would end the session a run was submitted in, and what the app reports of
      // a run is for the session that started it (lib/query-client.ts): with
      // nobody signed in, the toasts below would depend on whether an earlier
      // test had already made the first request.
      if (url === "/api/v1/auth/refresh") {
        return Promise.resolve(new Response("{}", { status: 401 }));
      }
      sent.push(`${init?.method ?? "GET"} ${url}`);
      return answer();
    }),
  );
}

function stubFetch(status: number, body: unknown) {
  stubFetchWith(() => Promise.resolve(jsonResponse(status, body)));
}

function job(over: Partial<BackupJob> = {}): BackupJob {
  return {
    id: JOB_ID,
    type: "vzdump",
    schedule: "sat 02:00",
    storage: "store01",
    mode: "snapshot",
    enabled: 1,
    ...over,
  };
}

// The app's own QueryClient, so a failed run reaches the operator through the
// same mutation-error toast it does in production.
function renderTable(jobs: BackupJob[]) {
  return render(
    <QueryClientProvider client={queryClient}>
      <BackupJobTable jobs={jobs} clusterId={CLUSTER} />
    </QueryClientProvider>,
  );
}

async function openConfirm(user: ReturnType<typeof userEvent.setup>) {
  await user.click(screen.getByRole("button", { name: "Run now" }));
  return screen.findByRole("alertdialog");
}

beforeEach(() => {
  sent = [];
  signInAsAdmin();
  // What the table's actions are gated on; the gate's own test sets less.
  useAuthStore.setState({ permissions: ["manage:backup", "delete:backup"] });
  stubFetch(200, {
    tasks: [],
    skipped: [],
    errors: [],
    unconfirmed: [],
    stops_running_backups: false,
  });
});

afterEach(() => {
  vi.unstubAllGlobals();
  vi.clearAllMocks();
  queryClient.clear();
  signOutForGood();
  useAuthStore.setState({ permissions: [] });
});

// Each action shows only to a caller its route admits, so a Viewer is not
// offered a click that answers 403.
describe("BackupJobTable — permissions", () => {
  it.each([
    [["view:backup"], []],
    [
      ["view:backup", "manage:backup"],
      ["Run now", "Edit"],
    ],
    [["view:backup", "delete:backup"], ["Delete"]],
  ])("with %j offers %j", (permissions, offered) => {
    useAuthStore.setState({ permissions });
    renderTable([job()]);
    for (const name of ["Run now", "Edit", "Delete"]) {
      expect(screen.queryAllByRole("button", { name })).toHaveLength(
        offered.includes(name) ? 1 : 0,
      );
    }
  });
});

// A disabled job does not run, whatever next-run Proxmox reports for it.
it.each([
  [1, false],
  [0, true],
])("with enabled=%s shows no next run: %s", (enabled, none) => {
  renderTable([job({ enabled, "next-run": 1_900_000_000 })]);
  const headers = screen.getAllByRole("columnheader");
  const col = headers.findIndex((h) => h.textContent === "Next run");
  const row = screen.getByTitle(JOB_ID).closest("tr");
  if (!row) throw new Error("no row");
  const cell = within(row).getAllByRole("cell")[col];
  expect(cell?.textContent === "-").toBe(none);
});

// The Job column showed the job's id, which for a job made in Nexara is a UUID.
it.each([
  [{ comment: "Nightly" }, "Nightly"],
  [{}, "All guests"],
  [{ pool: "pool01" }, "Pool pool01"],
  [{ all: 1, exclude: "101" }, "All guests except 101"],
])("names the job %j as %j", (over, want) => {
  renderTable([job(over)]);
  expect(screen.getByTitle(JOB_ID).textContent).toBe(want);
});

// The expanded row says what the job's options are, Proxmox's defaults included,
// and those Proxmox's editor does not show.
it("details a job's notifications, retention, notes and other options", async () => {
  const user = userEvent.setup();
  renderTable([
    job({
      mailto: "alice@example.com",
      "prune-backups": { "keep-last": "3" },
      "notes-template": "{{guestname}}",
      "exclude-path": ["/tmp/hz"],
    }),
  ]);
  await user.click(screen.getByTitle(JOB_ID));
  for (const text of [
    "Email to alice@example.com, always",
    "Keep last 3",
    "{{guestname}}",
    "exclude-path /tmp/hz",
  ]) {
    expect(screen.getByText(text)).toBeInTheDocument();
  }
});

describe("BackupJobTable — Run now", () => {
  // The Proxmox GUI asks "Start the selected backup job now?" before a run,
  // and so does this. The assertion that matters is that NOTHING is sent until
  // the operator agrees.
  it("asks first, and sends nothing until confirmed", async () => {
    const user = userEvent.setup();
    renderTable([job()]);

    const dialog = await openConfirm(user);
    expect(
      within(dialog).getByText(`Run backup job ${JOB_ID} now?`),
    ).toBeInTheDocument();
    expect(sent).toEqual([]);

    await user.click(within(dialog).getByRole("button", { name: "Run now" }));
    await waitFor(() => {
      expect(sent).toEqual([RUN_PATH]);
    });
  });

  it("sends nothing when cancelled", async () => {
    const user = userEvent.setup();
    renderTable([job()]);

    const dialog = await openConfirm(user);
    await user.click(within(dialog).getByRole("button", { name: "Cancel" }));
    await waitFor(() => {
      expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
    });
    expect(sent).toEqual([]);
  });

  // A second click while the first run is in flight would start a second run
  // on top of the first: the button stays disabled until the answer is in.
  it("will not run the job again while a run is pending", async () => {
    let release: () => void = () => undefined;
    stubFetchWith(
      () =>
        new Promise<Response>((resolve) => {
          release = () => {
            resolve(
              jsonResponse(200, {
                tasks: [{ node: "pve-01", upid: UPID_01 }],
                skipped: [],
                errors: [],
                unconfirmed: [],
                stops_running_backups: false,
              }),
            );
          };
        }),
    );
    const user = userEvent.setup();
    renderTable([job()]);

    const dialog = await openConfirm(user);
    await user.click(within(dialog).getByRole("button", { name: "Run now" }));
    await waitFor(() => {
      expect(sent).toEqual([RUN_PATH]);
    });

    const button = screen.getByRole("button", { name: "Run now" });
    expect(button).toBeDisabled();
    await user.click(button);
    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
    expect(sent).toEqual([RUN_PATH]);

    release();
    await waitFor(() => {
      expect(button).toBeEnabled();
    });
    expect(sent).toEqual([RUN_PATH]);
  });

  it.each([
    {
      name: "a job pinned to a node, in stop mode",
      job: job({ node: "pve-02", mode: "stop" }),
      says: [
        "on node pve-02",
        "This job's mode is stop, which shuts running guests down for their backups.",
      ],
      not: ["on every online node", "suspend"],
    },
    {
      name: "an unpinned job, in suspend mode",
      job: job({ mode: "suspend" }),
      says: [
        "on every online node",
        "This job's mode is suspend, which suspends guests for their backups.",
      ],
      not: ["on node ", "mode is stop"],
    },
    {
      name: "an unpinned job, in snapshot mode",
      job: job(),
      says: ["on every online node", "older backups may be pruned"],
      not: ["on node ", "mode is"],
    },
    {
      name: "a job that keeps every backup (remove 0)",
      job: job({ remove: false }),
      says: ["This job does not prune older backups."],
      not: ["may be pruned"],
    },
  ])("says where $name runs and what it interrupts", async (tc) => {
    const user = userEvent.setup();
    renderTable([tc.job]);

    const dialog = await openConfirm(user);
    const text = dialog.textContent;
    for (const s of tc.says) expect(text).toContain(s);
    for (const s of tc.not) expect(text).not.toContain(s);
  });

  // A 200 can carry certain failures and unconfirmed nodes beside the tasks
  // that started: each outcome gets its own toast, a node that failed is never
  // folded into the success, and a node that did not confirm is never called a
  // failure — a backup may be running there.
  it.each<{
    name: string;
    body: unknown;
    success?: unknown[];
    warning?: unknown[];
    error?: unknown[];
  }>([
    {
      name: "tasks beside failed, unconfirmed and idle nodes",
      body: {
        tasks: [
          { node: "pve-01", upid: UPID_01 },
          { node: "pve-02", upid: UPID_02 },
        ],
        skipped: ["pve-03"],
        errors: [
          {
            node: "pve-04",
            message: "node is not online (Proxmox reports it as offline)",
          },
        ],
        unconfirmed: [
          { node: "pve-05", message: "Failed to connect to Proxmox" },
          {
            node: "pve-06",
            message: "Proxmox answered with status 596 and no message",
          },
        ],
        stops_running_backups: false,
      },
      success: [
        `Backup job ${JOB_ID} started 2 backup tasks: pve-01, pve-02.`,
        { description: "Nothing to back up on pve-03." },
      ],
      error: [
        `Backup job ${JOB_ID} could not start on 1 node: pve-04: node is not online (Proxmox reports it as offline)`,
      ],
      warning: [
        `Backup job ${JOB_ID} did not confirm a start on 2 nodes — check the task list before running it again: pve-05: Failed to connect to Proxmox; pve-06: Proxmox answered with status 596 and no message`,
      ],
    },
    {
      name: "one task and nothing else",
      body: {
        tasks: [{ node: "pve-01", upid: UPID_01 }],
        skipped: [],
        errors: [],
        unconfirmed: [],
        stops_running_backups: false,
      },
      success: [`Backup job ${JOB_ID} started 1 backup task: pve-01.`],
    },
    {
      // With stop set, every node that answered had any running backup
      // stopped first — the idle one included.
      name: "a task with stop set",
      body: {
        tasks: [{ node: "pve-02", upid: UPID_02 }],
        skipped: ["pve-01"],
        errors: [],
        unconfirmed: [],
        stops_running_backups: true,
      },
      success: [
        `Backup job ${JOB_ID} started 1 backup task: pve-02.`,
        {
          description:
            "Nothing to back up on pve-01. The job has stop set: any backup already running on pve-01, pve-02 was stopped first.",
        },
      ],
    },
    {
      // A refusal can come after vzdump's stop step — the storage permission
      // check does — so with stop set the failure must not read as "nothing
      // happened" either.
      name: "a refusal with stop set",
      body: {
        tasks: [{ node: "pve-01", upid: UPID_01 }],
        skipped: [],
        errors: [{ node: "pve-02", message: "Proxmox API: permission denied" }],
        unconfirmed: [],
        stops_running_backups: true,
      },
      success: [
        `Backup job ${JOB_ID} started 1 backup task: pve-01.`,
        {
          description:
            "The job has stop set: any backup already running on pve-01 was stopped first.",
        },
      ],
      error: [
        `Backup job ${JOB_ID} could not start on 1 node: pve-02: Proxmox API: permission denied — with stop set, vzdump may also have stopped a backup already running on a node it refused afterwards.`,
      ],
    },
    {
      // Nothing started and nothing failed: an empty task list must not read
      // as a click that was dropped.
      name: "nothing to back up anywhere",
      body: {
        tasks: [],
        skipped: ["pve-01", "pve-02"],
        errors: [],
        unconfirmed: [],
        stops_running_backups: false,
      },
      warning: [
        `Backup job ${JOB_ID} found nothing to back up on pve-01, pve-02.`,
      ],
    },
    {
      // ...and with stop set, it must not read as if nothing happened.
      name: "nothing to back up, with stop set",
      body: {
        tasks: [],
        skipped: ["pve-01", "pve-02"],
        errors: [],
        unconfirmed: [],
        stops_running_backups: true,
      },
      warning: [
        `Backup job ${JOB_ID} found none of its guests on pve-01, pve-02, but has stop set: any backup already running there was stopped.`,
      ],
    },
    {
      // A list the answer left out, or sent as null, reads as empty: reading
      // it must not throw and turn a running backup into an error toast.
      name: "an answer missing its lists",
      body: { tasks: [{ node: "pve-01", upid: UPID_01 }] },
      success: [`Backup job ${JOB_ID} started 1 backup task: pve-01.`],
    },
    {
      name: "an answer with null lists",
      body: {
        tasks: [{ node: "pve-01", upid: UPID_01 }],
        skipped: null,
        errors: null,
        unconfirmed: null,
        stops_running_backups: null,
      },
      success: [`Backup job ${JOB_ID} started 1 backup task: pve-01.`],
    },
  ])("reports $name", async (tc) => {
    stubFetch(200, tc.body);
    const user = userEvent.setup();
    renderTable([job()]);

    const dialog = await openConfirm(user);
    await user.click(within(dialog).getByRole("button", { name: "Run now" }));

    await waitFor(() => {
      expect(sent).toEqual([RUN_PATH]);
    });
    // Wait for the run to settle — the button spins until it does — so the
    // absent toasts below are absent because they were not raised, not
    // because the answer had not arrived yet.
    await waitFor(() => {
      expect(screen.getByRole("button", { name: "Run now" })).toBeEnabled();
    });
    for (const [level, want] of [
      ["success", tc.success],
      ["warning", tc.warning],
      ["error", tc.error],
    ] as const) {
      const fn = vi.mocked(toast[level]);
      if (want === undefined) {
        expect(fn, `toast.${level}`).not.toHaveBeenCalled();
      } else {
        expect(fn, `toast.${level}`).toHaveBeenCalledTimes(1);
        expect(fn, `toast.${level}`).toHaveBeenCalledWith(...want);
      }
    }
  });

  // No task confirmed and a node failed: the server answers 502 naming every
  // node, and the operator sees exactly that — through the app's
  // mutation-error toast, since the hook defines no onError of its own.
  it("shows why a run that confirmed no task failed", async () => {
    const message = `Backup job ${JOB_ID} did not confirm that any backup started — check the task list before running it again. Unconfirmed on pve-01: Failed to connect to Proxmox.`;
    stubFetch(502, { error: "bad_gateway", message });
    const user = userEvent.setup();
    renderTable([job()]);

    const dialog = await openConfirm(user);
    await user.click(within(dialog).getByRole("button", { name: "Run now" }));

    await waitFor(() => {
      expect(vi.mocked(toast.error)).toHaveBeenCalledWith(message);
    });
    expect(vi.mocked(toast.error)).toHaveBeenCalledTimes(1);
    expect(vi.mocked(toast.success)).not.toHaveBeenCalled();
    expect(vi.mocked(toast.warning)).not.toHaveBeenCalled();
  });
});

describe("BackupJobTable — Delete", () => {
  const OTHER_ID = "backup-5e6f7a8b";
  const DELETE_PATH = `DELETE /api/v1/clusters/${CLUSTER}/backup-jobs/${OTHER_ID}`;

  /** Opens the delete confirmation of the SECOND job, so a delete aimed at
   *  the first row would show. */
  async function openDelete(user: ReturnType<typeof userEvent.setup>) {
    renderTable([job(), job({ id: OTHER_ID, storage: "store02" })]);
    const row = screen.getByTitle(OTHER_ID).closest("tr");
    if (!(row instanceof HTMLElement)) throw new Error("no row for the job");
    await user.click(within(row).getByRole("button", { name: "Delete" }));
    return screen.findByRole("alertdialog");
  }

  it("asks first, naming the job, and sends nothing yet", async () => {
    const user = userEvent.setup();
    const dialog = await openDelete(user);

    expect(
      within(dialog).getByRole("heading", {
        name: `Delete backup job ${OTHER_ID}?`,
      }),
    ).toBeInTheDocument();
    expect(dialog).toHaveTextContent(
      "The backups it already made stay on store02",
    );
    expect(sent).toEqual([]);
  });

  it("sends nothing when cancelled", async () => {
    const user = userEvent.setup();
    const dialog = await openDelete(user);

    await user.click(within(dialog).getByRole("button", { name: "Cancel" }));
    await waitFor(() => {
      expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
    });
    expect(sent).toEqual([]);
  });

  it("deletes exactly the job it was opened for, once", async () => {
    const user = userEvent.setup();
    const dialog = await openDelete(user);

    await user.click(within(dialog).getByRole("button", { name: "Delete" }));
    await waitFor(() => {
      expect(sent).toEqual([DELETE_PATH]);
    });
    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
  });
});
