/**
 * The Activity panel's row decoration, severity rules and sort ranks.
 *
 * Separate from TaskLogPanel.tsx so the pure logic is unit-testable and fast
 * refresh keeps working — the same split as features/tasks/lib/task-columns.ts,
 * which does this job for the Tasks tables. How each column renders, and what
 * it sorts on, is next door in activity-column-defs.tsx.
 */
import i18n from "@/lib/i18n";
import { spellOutKey } from "@/lib/spell-out-key";
import { resourceTypeLabel } from "@/features/events/lib/resource-types";
import type { AuditLogEntry } from "@/features/audit/api/audit-queries";
import type { SortState } from "@/hooks/useTableSort";
import { SYSTEM_USER_ID } from "@/lib/constants";
import {
  deriveTaskStatus,
  displayProgress,
  parseDetails,
  type DerivedTaskStatus,
  type ParsedDetails,
} from "./task-status";
import {
  haRequester,
  linkedTaskRole,
  type LinkedTaskRole,
} from "./linked-task";

/** The live poll's view of one task, keyed by UPID in TaskLogPanel state. */
export interface LiveTaskStatus {
  status: string;
  exitStatus: string;
  progress?: number;
}

/**
 * An audit action as a label: the name set for it in common:auditActions
 * (the History tabs' wording where they have one), every other one spelled
 * out in sentence case with its acronyms kept ("api_key_created" → "API key
 * created"). Title-casing each word read "Snapshot Create".
 */
export function formatAction(action: string): string {
  const spelled = spellOutKey(action.replace(/-/g, "_"));
  return i18n.t(`auditActions.${action}`, {
    ns: "common",
    defaultValue: spelled,
  });
}

/**
 * The account an entry was about, when it is not the one who made it; "" for none. By
 * address first: people pick their own display name, so it does not say who has access.
 */
export function targetUserLabel(
  entry: Pick<AuditLogEntry, "target_user_email" | "target_user_display_name">,
): string {
  return entry.target_user_email || entry.target_user_display_name || "";
}

/**
 * formatAction for one entry: a row about somebody else names them ("Shared with
 * alice@example.com", common:auditActionsFor; any other action, the action and the name).
 */
export function entryActionLabel(
  entry: Pick<
    AuditLogEntry,
    "action" | "target_user_email" | "target_user_display_name"
  >,
): string {
  const person = targetUserLabel(entry);
  if (person === "") return formatAction(entry.action);
  return i18n.t(`auditActionsFor.${entry.action}`, {
    ns: "common",
    person,
    defaultValue: `${formatAction(entry.action)}: ${person}`,
  });
}

export type Severity = "info" | "warning" | "error";

/**
 * How loudly an audit entry should read.
 *
 * Takes the details already parsed rather than the raw JSON. The Activity
 * panel parses them anyway to derive the row, so the raw form had it parsing
 * the same string twice per row; the audit table parses at the call instead.
 * `parseDetails` yields `{}` for the empty / "{}" / "null" / unparseable
 * cases, so the absent-details guard the raw form needed is the empty object.
 */
export function deriveSeverity(
  action: string,
  details: ParsedDetails,
): Severity {
  if (typeof details["error"] === "string" && details["error"] !== "")
    return "error";
  if (details["status"] === "failed" || details["status"] === "error")
    return "error";
  // A sync that stopped (ldap_sync) says so here; its action reads as routine.
  if (details["outcome"] === "failed") return "error";
  const a = action.toLowerCase();
  if (a.includes("error") || a.includes("failed") || a.includes("fail"))
    return "error";
  if (
    a.includes("delete") ||
    a.includes("destroy") ||
    a.includes("disable") ||
    a.includes("revoke") ||
    a.includes("reset") ||
    a.includes("stop") ||
    a.includes("shutdown") ||
    a.includes("suspend") ||
    a.includes("cancel") ||
    a.includes("refused")
  )
    return "warning";
  return "info";
}

export const SEVERITY_LABELS: Record<Severity, string> = {
  info: "info",
  warning: "warn",
  error: "error",
};

/**
 * A Nexara account's name for display.
 *
 * The one thing it adds over `display_name || email` is the seeded system
 * actor. Migration 000013 gives that row the display name "DRS Scheduler",
 * but four subsystems write under it — DRS, the scheduler, the rolling-update
 * orchestrator and the collector — so on a rolling-update row the seeded name
 * is simply wrong. "System" is true for all four.
 *
 * Takes the fields rather than an entry, so the audit page's user FILTER
 * can name its options by the same rule the rows are labelled with; it lists
 * `AuditUserRef`s, not audit entries. An account deleted since is named as it
 * was, and said to be gone. Empty when the row identifies no user at all (one
 * deleted before Nexara kept the names) — callers render an em dash rather
 * than inventing one.
 */
export function userLabel(
  id: string,
  displayName: string,
  email: string,
  removed: boolean,
): string {
  if (id === SYSTEM_USER_ID) return "System";
  const name = displayName || email;
  return removed && name ? i18n.t("audit:userRemoved", { name }) : name;
}

/**
 * Who to credit for an audit row — what the Activity drawer's User column and
 * the audit page's rows both show.
 *
 * A task Nexara ingested from Proxmox was performed by a *PVE* account, and
 * the collector records it in the details as `proxmox_user`. Every one of
 * those rows is written under the seeded system actor, so going by the users
 * join alone would credit a `root@pam` shutdown to Nexara's own background
 * user. Anything else is the Nexara account that wrote the entry.
 */
export function deriveActor(
  entry: Pick<
    AuditLogEntry,
    "user_id" | "user_display_name" | "user_email" | "user_removed"
  >,
  details: ParsedDetails,
): string {
  const pveUser = details["proxmox_user"];
  if (typeof pveUser === "string" && pveUser !== "") return pveUser;
  return userLabel(
    entry.user_id,
    entry.user_display_name,
    entry.user_email,
    entry.user_removed,
  );
}

/**
 * One activity row with everything the cells render already resolved.
 *
 * Computed once per entry rather than inside the row component, because the
 * sort accessors below must order on the SAME values that reach the screen —
 * severity is overridden by task failure, the action cell appends the resource,
 * and progress is derived. Sorting the raw fields would produce an order that
 * contradicts the table.
 */
export interface ActivityRowData {
  entry: AuditLogEntry;
  details: ParsedDetails;
  status: DerivedTaskStatus;
  /**
   * The server says this task is running and Proxmox has just confirmed it. The
   * server's word alone is not enough: a task on a node that went down stays
   * "running" there until the reconciler can reach the node or gives up on it.
   */
  confirmedRunning: boolean;
  severity: Severity;
  /**
   * The fraction the Progress cell draws, or null when there is none —
   * which covers BOTH a non-task entry and a task whose progress Proxmox
   * never reported. `status` is what tells those two apart, so the cell needs
   * both values: null + "running" is the indeterminate bar, null + anything
   * else is an em dash.
   */
  progress: number | null;
  actionLabel: string;
  resourceLabel: string;
  /** Who did it — see deriveActor. Empty when nothing identifies an actor. */
  actorLabel: string;
  exitStatusText: string;
  /** Which part of an HA action or a migration the row is; null for neither. */
  linkedRole: LinkedTaskRole | null;
  /** For an HA manager's task, who asked for it; see decorateActivities. */
  haRequester: string;
}

/**
 * The PBS task an entry records Nexara starting: its audit entry sits under
 * the server (resource_id) and names the task as pbs_upid, not upid, which is
 * how a Proxmox VE task is found. Null for any other entry.
 */
export function pbsTaskOf(
  entry: Pick<AuditLogEntry, "resource_type" | "resource_id">,
  details: ParsedDetails,
): { pbsId: string; upid: string } | null {
  const upid = details["pbs_upid"];
  if (
    entry.resource_type !== "pbs_server" ||
    typeof upid !== "string" ||
    upid === ""
  ) {
    return null;
  }
  return { pbsId: entry.resource_id, upid };
}

export function decorateActivity(
  entry: AuditLogEntry,
  taskStatuses: Record<string, LiveTaskStatus>,
): ActivityRowData {
  const details = parseDetails(entry.details);
  const live = details.upid ? taskStatuses[details.upid] : undefined;
  const status = deriveTaskStatus(entry, details, live);

  // A failed task outranks whatever the action name suggests.
  const severity: Severity =
    status === "failed" ? "error" : deriveSeverity(entry.action, details);

  // Non-task entries (a login, a token mint) have no progress to draw at all —
  // distinct from a task whose progress Proxmox never reported.
  const progress =
    status === "none"
      ? null
      : displayProgress(status, entry.task_progress ?? null, live?.progress);

  const resourceLabel = deriveResourceLabel(entry, details);

  const exitStatusText =
    live?.exitStatus ||
    entry.task_exit_status ||
    (typeof details["status"] === "string" ? details["status"] : "");

  return {
    entry,
    details,
    status,
    confirmedRunning:
      entry.task_status === "running" && live?.status === "running",
    severity,
    progress,
    actionLabel: entryActionLabel(entry),
    resourceLabel,
    actorLabel: deriveActor(entry, details),
    exitStatusText,
    linkedRole: linkedTaskRole(details),
    haRequester: haRequester(details, NO_ROWS),
  };
}

const UUID_RE =
  /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

/** What a refused request (request_refused) asked for, "PUT /api/v1/…"; "" on any other row. */
export function refusedRoute(details: ParsedDetails): string {
  return typeof details["route"] === "string" &&
    typeof details["method"] === "string"
    ? `${details["method"]} ${details["route"]}`
    : "";
}

/**
 * What a row is about: the guest's name and VMID where the server resolved
 * one, else the name the details carry, a refused request's route, a node shell's node, or the VMID. A
 * bare id says nothing ("Signed in — 00000000-…"), so a user's id is left off
 * and another kind's is named by its kind ("Deleted — Report").
 */
function deriveResourceLabel(
  entry: AuditLogEntry,
  details: ParsedDetails,
): string {
  if (entry.resource_name) {
    return entry.resource_vmid
      ? `${entry.resource_name} (${String(entry.resource_vmid)})`
      : entry.resource_name;
  }
  const rn =
    typeof details["resource_name"] === "string"
      ? details["resource_name"]
      : "";
  const ri =
    typeof details["resource_id"] === "string" ? details["resource_id"] : "";
  if (rn) return ri ? `${rn} (${ri})` : rn;
  const refused = refusedRoute(details);
  if (refused) return refused;
  if (details["type"] === "node_shell" && typeof details["node"] === "string") {
    return details["node"];
  }
  if (entry.resource_vmid > 0) return `VMID ${String(entry.resource_vmid)}`;
  if (UUID_RE.test(entry.resource_id)) {
    return entry.resource_type === "auth"
      ? ""
      : resourceTypeLabel(entry.resource_type);
  }
  return entry.resource_id;
}

/**
 * A console token minted for a page's console preview, not for a console the
 * user opened: one per guest page visit, so it is left out of the panel (the
 * audit log keeps it).
 */
function isPreviewConsoleMint(row: ActivityRowData): boolean {
  return (
    row.entry.action === "console_token_mint" && row.details["silent"] === true
  );
}

const NO_ROWS: ReadonlyMap<string, string> = new Map();

/**
 * Every entry decorated, and each HA manager's task told who asked for it.
 * That is the actor of the request's row, which only the list as a whole can
 * say: the request is another entry, usually the one just below.
 */
export function decorateActivities(
  entries: AuditLogEntry[],
  taskStatuses: Record<string, LiveTaskStatus>,
): ActivityRowData[] {
  const rows = entries
    .map((e) => decorateActivity(e, taskStatuses))
    .filter((r) => !isPreviewConsoleMint(r));
  const actorByUpid = new Map(
    rows.flatMap((r) =>
      r.details.upid && r.actorLabel
        ? [[r.details.upid, r.actorLabel] as const]
        : [],
    ),
  );
  for (const row of rows) {
    if (row.linkedRole === "ha-worker") {
      row.haRequester = haRequester(row.details, actorByUpid);
    }
  }
  return rows;
}

/**
 * The Action cell as one string — what that column sorts on, and what the
 * task-progress dialog titles itself with. The cell renders the two halves
 * separately, so this is the only place the em dash is composed, and the only
 * place a row with no resource is kept from trailing one.
 */
export function activityLabel(row: ActivityRowData): string {
  return row.resourceLabel
    ? `${row.actionLabel} — ${row.resourceLabel}`
    : row.actionLabel;
}

/** What the collapsed Activity strip says in one line. */
export interface ActivitySummary {
  runningCount: number;
  /**
   * The running task to name. One Proxmox has just confirmed comes first: a
   * task stranded on a node that went down also reads "running", and is the
   * worse answer to "what is happening now".
   */
  featured: ActivityRowData | null;
  /** The newest entry of any kind; null on an empty feed. */
  latest: ActivityRowData | null;
}

function newest(rows: ActivityRowData[]): ActivityRowData | null {
  let best: ActivityRowData | null = null;
  for (const row of rows) {
    if (
      best === null ||
      Date.parse(row.entry.created_at) > Date.parse(best.entry.created_at)
    ) {
      best = row;
    }
  }
  return best;
}

export function summarizeActivity(rows: ActivityRowData[]): ActivitySummary {
  const running = rows.filter((r) => r.status === "running");
  return {
    runningCount: running.length,
    featured:
      newest(running.filter((r) => r.confirmedRunning)) ?? newest(running),
    // A worker task (an HA manager's, a migration's start on its target)
    // follows the row that asked for it; naming it read "Last: Start" right
    // after a migration.
    latest:
      newest(
        rows.filter(
          (r) =>
            r.linkedRole !== "ha-worker" && r.linkedRole !== "migration-start",
        ),
      ) ?? newest(rows),
  };
}

export type ActivitySortKey =
  "status" | "level" | "action" | "user" | "cluster" | "progress" | "time";

/**
 * Rank by what the badge MEANS, not what it reads. Alphabetically the first
 * click on Level would put "error" first only by luck and "info" before
 * "warn" always; ranking makes an ascending click mean "worst first" on both
 * of these columns.
 *
 * "none" ranks as null — a login is not a task with an unknown outcome, it has
 * no outcome, and useTableSort floats nulls to the bottom in both directions
 * so a screenful of them never buries the tasks.
 *
 * Read by the `sortValue`s in activity-column-defs.tsx; they live here, with
 * the types they rank, so the JSX file holds only what needs a renderer.
 */
export const STATUS_RANK: Record<DerivedTaskStatus, number | null> = {
  failed: 0,
  unknown: 0.5,
  ok: 1,
  running: 2,
  none: null,
};
export const SEVERITY_RANK: Record<Severity, number> = {
  error: 0,
  warning: 1,
  info: 2,
};

export const activityRowKey = (r: ActivityRowData) => r.entry.id;

/** Newest first — the order the panel has always opened with. */
export const DEFAULT_ACTIVITY_SORT: SortState<ActivitySortKey> = {
  key: "time",
  direction: "desc",
};

/** What the drawer's header filter shows. */
export type ActivityFilter = "all" | "errors" | "other";

/**
 * An error, to the drawer's count and filter: whatever the Level column calls
 * one. So a failed task, and a row with no task behind it, such as a TLS
 * mismatch or a failed sync. A cluster that is down, or that Nexara reaches
 * through another node, adds one such row when that starts; the row saying it
 * is over reads as info.
 */
export function isErrorActivity(row: ActivityRowData): boolean {
  return row.severity === "error";
}

export function filterActivity(
  rows: ActivityRowData[],
  filter: ActivityFilter,
): ActivityRowData[] {
  if (filter === "all") return rows;
  const wantErrors = filter === "errors";
  return rows.filter((r) => isErrorActivity(r) === wantErrors);
}

/**
 * Tasks Proxmox confirms running go first while the table is in its default
 * order: a long task's entry is older than most of the feed, and the drawer is
 * only a few rows tall. Confirmed, so tasks stranded on a dead node do not take
 * those rows. A sort the user chose is left exactly as they chose it.
 */
export function pinRunningFirst(
  rows: ActivityRowData[],
  sort: SortState<ActivitySortKey> | null,
): ActivityRowData[] {
  if (
    sort?.key !== DEFAULT_ACTIVITY_SORT.key ||
    sort.direction !== DEFAULT_ACTIVITY_SORT.direction
  ) {
    return rows;
  }
  return [
    ...rows.filter((r) => r.confirmedRunning),
    ...rows.filter((r) => !r.confirmedRunning),
  ];
}
