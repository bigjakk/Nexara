import { describe, it, expect } from "vitest";
import {
  DEFAULT_ACTIVITY_SORT,
  activityLabel,
  decorateActivity,
  deriveActor,
  filterActivity,
  pinRunningFirst,
  summarizeActivity,
  userLabel,
  type LiveTaskStatus,
  entryActionLabel,
  formatAction,
  decorateActivities,
} from "./activity-columns";
import { SYSTEM_USER_ID } from "@/lib/constants";
import { ACTIVITY_COLUMN_DEFS } from "./activity-column-defs";
import { sortAccessorsFrom } from "@/hooks/useColumnLayout";
import type { AuditLogEntry } from "@/features/audit/api/audit-queries";

function entry(over: Partial<AuditLogEntry>): AuditLogEntry {
  return {
    id: "a1",
    cluster_id: "c1",
    user_id: "u1",
    resource_type: "vm",
    resource_id: "r1",
    action: "vm_start",
    details: "{}",
    created_at: "2026-09-01T10:00:00Z",
    source: "nexara",
    user_email: "u@example.com",
    user_display_name: "U",
    user_removed: false,
    cluster_name: "cluster01",
    cluster_removed: false,
    resource_vmid: 0,
    resource_name: "",
    ...over,
  };
}

const noLive: Record<string, LiveTaskStatus> = {};

/** What the table actually sorts on — derived from the columns, the same way
 *  useDataTable does it for the panel. */
const ACCESSORS = sortAccessorsFrom(ACTIVITY_COLUMN_DEFS);

describe("ACTIVITY_COLUMN_DEFS", () => {
  it("hides User, Cluster and Progress below md, where the drawer has no room", () => {
    // Which three, specifically. The drawer is the narrowest table in the app,
    // so something has to go on a phone, and these are the columns whose loss
    // costs least: the cluster is usually one repeated value, progress is
    // already in the row's status, and the actor is usually the person holding
    // the phone. All three are still in the expanded row. Identity and time
    // are what the drawer is for and stay at every width.
    const hidden = ACTIVITY_COLUMN_DEFS.filter((c) => c.hideBelowMd).map(
      (c) => c.key,
    );
    expect(hidden).toEqual(["user", "cluster", "progress"]);
  });

  it("gives every column a width, so table-fixed has one to use", () => {
    for (const col of ACTIVITY_COLUMN_DEFS) {
      expect(col.width).toBeGreaterThan(0);
    }
  });

  it("gives every column a sort accessor", () => {
    // A column with neither sortValue nor sortable renders an inert heading —
    // it looks sortable and does nothing when clicked.
    for (const col of ACTIVITY_COLUMN_DEFS) {
      expect(col.sortValue).toBeTypeOf("function");
    }
  });

  it("puts Progress between Cluster and Time, with User after Action", () => {
    const keys = ACTIVITY_COLUMN_DEFS.map((c) => c.key);
    expect(keys.indexOf("user")).toBe(keys.indexOf("action") + 1);
    expect(keys.indexOf("cluster")).toBe(keys.indexOf("user") + 1);
    expect(keys.indexOf("progress")).toBe(keys.indexOf("cluster") + 1);
    expect(keys.indexOf("time")).toBe(keys.indexOf("progress") + 1);
  });

  it("opens newest-first, as the panel always has", () => {
    expect(DEFAULT_ACTIVITY_SORT).toEqual({ key: "time", direction: "desc" });
  });
});

describe("decorateActivity", () => {
  it("gives a non-task entry no progress at all", () => {
    // A login has no outcome — distinct from a task whose progress Proxmox
    // never reported, and it must not draw a bar.
    const row = decorateActivity(entry({ action: "login" }), noLive);
    expect(row.status).toBe("none");
    expect(row.progress).toBeNull();
  });

  it("shows a completed task as full even with no stored progress", () => {
    const row = decorateActivity(
      entry({
        details: JSON.stringify({ upid: "UPID:x" }),
        task_status: "completed",
      }),
      noLive,
    );
    expect(row.progress).toBe(1);
  });

  it("prefers the live poll's fraction for a running task", () => {
    const row = decorateActivity(
      entry({
        details: JSON.stringify({ upid: "UPID:x" }),
        task_status: "running",
        task_progress: 0.2,
      }),
      { "UPID:x": { status: "running", exitStatus: "", progress: 0.62 } },
    );
    expect(row.progress).toBe(0.62);
  });

  it("falls back to the server's fraction before any live poll arrives", () => {
    const row = decorateActivity(
      entry({
        details: JSON.stringify({ upid: "UPID:x" }),
        task_status: "running",
        task_progress: 0.2,
      }),
      noLive,
    );
    expect(row.progress).toBe(0.2);
  });

  it("escalates severity to error when the task failed", () => {
    // The action name says nothing alarming; the task outcome does.
    const row = decorateActivity(
      entry({
        action: "vm_start",
        details: JSON.stringify({ upid: "UPID:x" }),
        task_status: "failed",
      }),
      noLive,
    );
    expect(row.severity).toBe("error");
  });

  it("reads a stopped sync as an error", () => {
    // ldap_sync's name says nothing alarming; its outcome does.
    const row = decorateActivity(
      entry({
        action: "ldap_sync",
        details: JSON.stringify({
          outcome: "failed",
          reason: "connection_failed",
        }),
      }),
      noLive,
    );
    expect(row.severity).toBe("error");
  });
});

describe("activityLabel", () => {
  it("leaves no trailing dash on a row with no resource", () => {
    // What the task-progress dialog titles itself with. A login has no
    // resource at all, and the dialog used to compose this string without the
    // guard the Action column sorts through — so it read "Login — ".
    const row = decorateActivity(
      entry({ action: "login", resource_id: "" }),
      noLive,
    );
    expect(row.resourceLabel).toBe("");
    expect(activityLabel(row)).toBe("Signed in");
  });
});

describe("deriveActor", () => {
  it("credits an ingested Proxmox task to the PVE account that ran it", () => {
    // Every ingested row is written under the seeded system actor, so the
    // users join would credit a root@pam shutdown to "DRS Scheduler".
    const row = decorateActivity(
      entry({
        source: "proxmox",
        user_id: SYSTEM_USER_ID,
        user_display_name: "DRS Scheduler",
        details: JSON.stringify({ upid: "UPID:x", proxmox_user: "root@pam" }),
      }),
      noLive,
    );
    expect(row.actorLabel).toBe("root@pam");
  });

  it('calls a background action "System", not by the seeded display name', () => {
    // 000013 seeds the system user as "DRS Scheduler", which names one of the
    // four subsystems that write under it; a rolling update is not the DRS.
    const row = decorateActivity(
      entry({ user_id: SYSTEM_USER_ID, user_display_name: "DRS Scheduler" }),
      noLive,
    );
    expect(row.actorLabel).toBe("System");
  });

  it("prefers a signed-in user's display name over their email", () => {
    const row = decorateActivity(
      entry({ user_display_name: "Alice", user_email: "a@example.com" }),
      noLive,
    );
    expect(row.actorLabel).toBe("Alice");
  });

  it("falls back to the email when the display name is blank", () => {
    const row = decorateActivity(
      entry({ user_display_name: "", user_email: "a@example.com" }),
      noLive,
    );
    expect(row.actorLabel).toBe("a@example.com");
  });

  it("resolves to empty when nothing identifies an actor", () => {
    // An account deleted before Nexara kept the names. The cell shows an em
    // dash for that rather than inventing one.
    expect(
      deriveActor(entry({ user_display_name: "", user_email: "" }), {}),
    ).toBe("");
  });

  it("says when the account has been deleted since", () => {
    expect(deriveActor(entry({ user_removed: true }), {})).toBe("U (deleted)");
  });
});

describe("userLabel", () => {
  it("names the system actor for a row that is not an audit entry", () => {
    // The audit page's User filter lists AuditUserRefs, not entries. It has to
    // name its options by the same rule the rows are labelled with, or the
    // dropdown offers "DRS Scheduler" for the rows that read "System".
    expect(
      userLabel(SYSTEM_USER_ID, "DRS Scheduler", "system@nexara.local", false),
    ).toBe("System");
  });

  it("leaves every other account alone", () => {
    expect(userLabel("u1", "Alice", "a@example.com", false)).toBe("Alice");
    expect(userLabel("u1", "", "a@example.com", false)).toBe("a@example.com");
  });
});

describe("filterActivity", () => {
  // Errors go by the Level column: a failed task, and a row with no task behind
  // it. A warning is not one.
  const rows = [
    decorateActivity(entry({ id: "ok" }), noLive),
    decorateActivity(entry({ id: "warning", action: "vm_stop" }), noLive),
    decorateActivity(
      entry({
        id: "task",
        task_status: "failed",
        details: JSON.stringify({ upid: "U" }),
      }),
      noLive,
    ),
    decorateActivity(
      entry({
        id: "no-task",
        action: "tls_fingerprint_mismatch",
        details: JSON.stringify({ error: "certificate changed" }),
      }),
      noLive,
    ),
  ];

  it.each([
    ["all", ["ok", "warning", "task", "no-task"]],
    ["errors", ["task", "no-task"]],
    ["other", ["ok", "warning"]],
  ] as const)("%s keeps %j", (filter, ids) => {
    expect(filterActivity(rows, filter).map((r) => r.entry.id)).toEqual(ids);
  });
});

describe("pinRunningFirst", () => {
  // "stuck" is running only on the server's word, as a task on a dead node is.
  // "gave-up" only on an old poll's: the server has moved on and nothing polls it.
  const live: Record<string, LiveTaskStatus> = {
    running: { status: "running", exitStatus: "" },
    "gave-up": { status: "running", exitStatus: "" },
  };
  const serverStatus: Record<string, string> = {
    new: "completed",
    stuck: "running",
    "gave-up": "timeout",
    running: "running",
    old: "completed",
  };
  const rows = Object.entries(serverStatus).map(([id, task_status]) =>
    decorateActivity(
      entry({ id, task_status, details: JSON.stringify({ upid: id }) }),
      live,
    ),
  );

  it.each([
    [
      "the default sort",
      DEFAULT_ACTIVITY_SORT,
      ["running", "new", "stuck", "gave-up", "old"],
    ],
    [
      "a sort the user chose",
      { key: "time", direction: "asc" },
      ["new", "stuck", "gave-up", "running", "old"],
    ],
  ] as const)("orders rows for %s", (_name, sort, ids) => {
    expect(pinRunningFirst(rows, sort).map((r) => r.entry.id)).toEqual(ids);
  });
});

describe("activity sort accessors", () => {
  it("ranks status worst-first so an ascending click surfaces failures", () => {
    const rank = (task_status: string) =>
      ACCESSORS.status(
        decorateActivity(
          entry({ details: JSON.stringify({ upid: "U" }), task_status }),
          noLive,
        ),
      );
    expect(rank("failed")).toBeLessThan(rank("completed") as number);
    expect(rank("completed")).toBeLessThan(rank("running") as number);
  });

  it("ranks a non-task entry as null so it never leads either direction", () => {
    expect(
      ACCESSORS.status(decorateActivity(entry({ action: "login" }), noLive)),
    ).toBeNull();
  });

  it("ranks level by severity, not alphabetically", () => {
    // Alphabetically "error" < "info" < "warn" would bury warnings below info.
    const rank = (action: string) =>
      ACCESSORS.level(decorateActivity(entry({ action }), noLive));
    expect(rank("vm_delete_failed")).toBeLessThan(rank("vm_delete") as number);
    expect(rank("vm_delete")).toBeLessThan(rank("vm_start") as number);
  });

  it("sorts Action on the whole visible string, resource included", () => {
    const row = decorateActivity(
      entry({ action: "vm_start", resource_name: "web01", resource_vmid: 101 }),
      noLive,
    );
    expect(ACCESSORS.action(row)).toBe("VM start — web01 (101)");
  });

  it("sorts User on the resolved actor, not the raw join column", () => {
    // The cell shows the PVE account for an ingested task; ordering on
    // user_display_name would file that row under the system user instead.
    const row = decorateActivity(
      entry({
        source: "proxmox",
        user_id: SYSTEM_USER_ID,
        user_display_name: "DRS Scheduler",
        details: JSON.stringify({ upid: "UPID:x", proxmox_user: "root@pam" }),
      }),
      noLive,
    );
    expect(ACCESSORS.user(row)).toBe("root@pam");
  });

  it("treats an unattributable row as absent, matching its em dash", () => {
    expect(
      ACCESSORS.user(
        decorateActivity(
          entry({ user_display_name: "", user_email: "" }),
          noLive,
        ),
      ),
    ).toBeNull();
  });

  it("treats a blank cluster as absent, matching the em dash the cell shows", () => {
    expect(
      ACCESSORS.cluster(decorateActivity(entry({ cluster_name: "" }), noLive)),
    ).toBeNull();
  });

  it("sorts Time as epoch, not rendered text", () => {
    expect(
      ACCESSORS.time(
        decorateActivity(entry({ created_at: "2026-09-01T10:00:00Z" }), noLive),
      ),
    ).toBe(Date.parse("2026-09-01T10:00:00Z"));
  });
});

describe("summarizeActivity", () => {
  const task = (id: string, createdAt: string, taskStatus: string) =>
    entry({
      id,
      created_at: createdAt,
      task_status: taskStatus,
      details: JSON.stringify({ upid: `UPID:${id}` }),
    });
  const confirmed = (id: string): Record<string, LiveTaskStatus> => ({
    [`UPID:${id}`]: { status: "running", exitStatus: "" },
  });

  it.each([
    {
      name: "an empty feed has nothing to say",
      entries: [],
      live: noLive,
      want: { runningCount: 0, featured: undefined, latest: undefined },
    },
    {
      name: "with nothing running it falls back to the newest entry",
      entries: [
        task("old", "2026-09-01T10:00:00Z", "completed"),
        task("new", "2026-09-01T12:00:00Z", "completed"),
      ],
      live: noLive,
      want: { runningCount: 0, featured: undefined, latest: "new" },
    },
    {
      name: "a running task Proxmox has not confirmed is still named",
      entries: [
        task("done", "2026-09-01T12:00:00Z", "completed"),
        task("run", "2026-09-01T10:00:00Z", "running"),
      ],
      live: noLive,
      want: { runningCount: 1, featured: "run", latest: "done" },
    },
    {
      name: "a confirmed task is named over a newer unconfirmed one",
      entries: [
        task("stranded", "2026-09-01T12:00:00Z", "running"),
        task("live", "2026-09-01T10:00:00Z", "running"),
      ],
      live: confirmed("live"),
      want: { runningCount: 2, featured: "live", latest: "stranded" },
    },
    {
      // It read "Last: Start" right after a migration: the target's start is
      // the migration's worker, and the row that asked for it is the news.
      name: "a migration's start on its target is not the latest",
      entries: [
        task("migrate", "2026-09-01T10:00:00Z", "completed"),
        entry({
          id: "target-start",
          created_at: "2026-09-01T10:00:05Z",
          details: JSON.stringify({ migration_upid: "UPID:migrate" }),
        }),
      ],
      live: noLive,
      want: { runningCount: 0, featured: undefined, latest: "migrate" },
    },
  ])("$name", ({ entries, live, want }) => {
    const summary = summarizeActivity(
      entries.map((e) => decorateActivity(e, live)),
    );
    expect({
      runningCount: summary.runningCount,
      featured: summary.featured?.entry.id,
      latest: summary.latest?.entry.id,
    }).toEqual(want);
  });
});

// The Activity panel, the audit log and PBS task rows all label actions here.
describe("formatAction", () => {
  it.each([
    ["snapshot_create", "Take snapshot"],
    ["console_token_mint", "Console opened"],
    ["backup_triggered", "Backup triggered"],
    ["api_key_created", "API key created"],
    ["convert-to-template", "Convert to template"],
  ])("labels %j as %j", (action, want) => {
    expect(formatAction(action)).toBe(want);
  });
});

describe("entryActionLabel", () => {
  const who = "bob@example.com";
  it.each([
    ["portal_member_add", { target_user_email: who }, `Shared with ${who}`],
    [
      "portal_member_add",
      { target_user_email: who, target_user_display_name: "Bob" },
      `Shared with ${who}`,
    ],
    // By address, whatever they call themselves. An action with no wording of its own still names the person.
    ["role_assigned", { target_user_email: who }, `Role assigned: ${who}`],
    // Nobody else, or an account that is gone.
    ["portal_member_add", {}, "Machine shared"],
  ])("labels %j about %j as %j", (action, target, want) => {
    expect(entryActionLabel({ action, ...target })).toBe(want);
  });
});

describe("resourceLabel", () => {
  const uuid = "00000000-0000-4000-8000-0000000000a1";
  it.each([
    [
      "a user's id on a sign-in",
      { action: "login", resource_type: "auth", resource_id: uuid },
      "",
    ],
    [
      "a report run's id",
      { action: "deleted", resource_type: "report", resource_id: uuid },
      "Report",
    ],
    [
      "a node shell's token",
      {
        action: "console_token_mint",
        resource_type: "auth",
        resource_id: uuid,
        details: JSON.stringify({
          type: "node_shell",
          node: "pve-01",
          vmid: 0,
        }),
      },
      "pve-01",
    ],
    [
      "a refused request",
      {
        action: "request_refused",
        resource_type: "auth",
        resource_id: uuid,
        details: JSON.stringify({
          method: "PUT",
          route: "/api/v1/clusters/:cluster_id",
        }),
      },
      "PUT /api/v1/clusters/:cluster_id",
    ],
    [
      "a restore of a guest that no longer exists",
      {
        action: "backup_restored",
        resource_type: "backup",
        resource_id: "9902/vm",
        resource_vmid: 9902,
      },
      "VMID 9902",
    ],
  ])("names %s as %j", (_label, fields, want) => {
    const row = decorateActivity(
      entry({ resource_name: "", resource_vmid: 0, ...fields }),
      noLive,
    );
    expect(row.resourceLabel).toBe(want);
  });
});

describe("decorateActivities", () => {
  // A guest page's console preview mints a token on every visit; the panel
  // read "Last: Console opened" instead of the last task.
  it("leaves out the console preview's tokens, not a console the user opened", () => {
    const mint = (id: string, silent: boolean) =>
      entry({
        id,
        action: "console_token_mint",
        details: JSON.stringify({ type: "vm_vnc", vmid: 100, silent }),
      });
    const rows = decorateActivities(
      [mint("preview", true), mint("opened", false)],
      noLive,
    );
    expect(rows.map((r) => r.entry.id)).toEqual(["opened"]);
  });
});
