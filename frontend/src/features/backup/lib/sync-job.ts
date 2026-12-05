import { formatUptime } from "@/lib/format";
import type { PBSSnapshot, PBSSyncJob } from "../types/backup";
import type {
  PBSSyncJobConfig,
  SyncDirection,
  SyncJobChange,
  SyncJobCreate,
  SyncJobDeletable,
} from "../types/pbs-sync";
import { pbsUpidStart } from "./pbs-live-tasks";

// A sync job's editor, as PBS's own (www/window/SyncJobEdit.js): a new job's
// body names what was filled in, and a change names what moved, an emptied
// option as delete, so PBS keeps everything else as it is.

/** How a group filter acts: PBS adds the included groups, then takes out the excluded. */
export type GroupFilterBehavior = "include" | "exclude";

/** What a group filter matches: a backup type, one group, or a regular expression. */
export type GroupFilterKind = "type" | "group" | "regex";

/** One row of the Group Filter tab. */
export interface GroupFilterRow {
  behavior: GroupFilterBehavior;
  kind: GroupFilterKind;
  /** vm, ct or host for a type; "<type>/<id>" for a group; the expression for a regex. */
  value: string;
}

/** The editor's fields: the Options tab, its advanced fields and the Group Filter tab. */
export interface SyncJobForm {
  direction: SyncDirection;
  /** A pull from another datastore of this server, with no remote. */
  local: boolean;
  store: string;
  /** "" is the root namespace, as for remoteNs. */
  ns: string;
  owner: string;
  /** "" runs the job only when it is started. */
  schedule: string;
  /** What a pull reads (rate-in) or a push writes (rate-out) a second; "" unlimited. */
  rate: string;
  remote: string;
  remoteStore: string;
  remoteNs: string;
  /** "" is every level. */
  maxDepth: string;
  removeVanished: boolean;
  comment: string;
  /** A new job's id; "" lets the server make one. */
  id: string;
  /** "" transfers every snapshot. */
  transferLast: string;
  /** "" is PBS's one group at a time. */
  workerThreads: string;
  resyncCorrupt: boolean;
  encryptedOnly: boolean;
  verifiedOnly: boolean;
  runOnMount: boolean;
  /** Only with runOnMount, as PBS refuses it otherwise. */
  unmountOnDone: boolean;
  /** A push job's active key id; "" is none. */
  activeKey: string;
  /** A push job's associated keys, a pull job's decryption keys. */
  associatedKeys: string[];
  groupFilters: GroupFilterRow[];
}

/** The rate limit a job's direction takes, as PBS's editor shows one of the two. */
export function rateKey(direction: SyncDirection): "rate-in" | "rate-out" {
  return direction === "push" ? "rate-out" : "rate-in";
}

/**
 * A new job's fields, as PBS's Add opens them: hourly, and owned by `owner`,
 * Nexara's own token, where PBS's GUI fills in the signed-in user.
 */
export function newSyncJobForm(
  direction: SyncDirection,
  owner: string,
): SyncJobForm {
  return {
    direction,
    local: false,
    store: "",
    ns: "",
    owner,
    schedule: "hourly",
    rate: "",
    remote: "",
    remoteStore: "",
    remoteNs: "",
    maxDepth: "",
    removeVanished: false,
    comment: "",
    id: "",
    transferLast: "",
    workerThreads: "",
    resyncCorrupt: false,
    encryptedOnly: false,
    verifiedOnly: false,
    runOnMount: false,
    unmountOnDone: false,
    activeKey: "",
    associatedKeys: [],
    groupFilters: [],
  };
}

/** A job's fields, from the configuration it was read with. */
export function syncJobForm(config: PBSSyncJobConfig): SyncJobForm {
  const direction = config["sync-direction"] ?? "pull";
  const depth = config["max-depth"];
  const count = (n: number | undefined) => (n === undefined ? "" : String(n));
  return {
    direction,
    local: direction === "pull" && !config.remote,
    store: config.store,
    ns: config.ns ?? "",
    owner: config.owner ?? "",
    schedule: config.schedule ?? "",
    rate: config[rateKey(direction)] ?? "",
    remote: config.remote ?? "",
    remoteStore: config["remote-store"],
    remoteNs: config["remote-ns"] ?? "",
    maxDepth: count(depth),
    removeVanished: config["remove-vanished"] ?? false,
    comment: config.comment ?? "",
    id: config.id,
    transferLast: count(config["transfer-last"]),
    workerThreads: count(config["worker-threads"]),
    resyncCorrupt: config["resync-corrupt"] ?? false,
    encryptedOnly: config["encrypted-only"] ?? false,
    verifiedOnly: config["verified-only"] ?? false,
    runOnMount: config["run-on-mount"] ?? false,
    unmountOnDone: config["unmount-on-done"] ?? false,
    activeKey: config["active-encryption-key"] ?? "",
    associatedKeys: config["associated-key"] ?? [],
    groupFilters: groupFilterRows(config["group-filter"] ?? []),
  };
}

// PBS's SAFE_ID_RE, which its editor holds a new job's id to.
const SAFE_ID = /^[A-Za-z0-9_][A-Za-z0-9._-]*$/;

/** A whole number from lo to hi, or "" for none. */
function countIn(text: string, lo: number, hi: number): boolean {
  if (text === "") return true;
  const n = Number(text);
  return Number.isInteger(n) && n >= lo && n <= hi;
}

/**
 * The values PBS would refuse, each by its field: a job id that is not a safe
 * id, a Transfer last below 1, Group workers outside 1 to 32.
 */
export function syncJobValueProblems(form: SyncJobForm) {
  return {
    id: form.id.trim() !== "" && !SAFE_ID.test(form.id.trim()),
    transferLast: !countIn(form.transferLast, 1, Number.MAX_SAFE_INTEGER),
    workerThreads: !countIn(form.workerThreads, 1, 32),
  };
}

/** Why the fields cannot be saved yet, or null when they can. */
export function syncJobFormProblem(
  form: SyncJobForm,
): "store" | "remote" | "remoteStore" | "value" | null {
  if (form.store === "") return "store";
  if (!form.local && form.remote.trim() === "") return "remote";
  if (form.remoteStore.trim() === "") return "remoteStore";
  if (Object.values(syncJobValueProblems(form)).some(Boolean)) return "value";
  return null;
}

/**
 * A new job's body: each field filled in, a flag only when on, and the
 * direction only for a push (pull is PBS's default, and a PBS before 3.3 knows
 * no direction). A local job sends no remote and no rate limit, as PBS's
 * editor disables both.
 */
export function syncJobCreateBody(form: SyncJobForm): SyncJobCreate {
  const body: SyncJobCreate = {
    store: form.store,
    "remote-store": form.remoteStore.trim(),
  };
  if (form.direction === "push") body["sync-direction"] = "push";
  if (!form.local && form.remote.trim()) body.remote = form.remote.trim();
  if (form.ns) body.ns = form.ns;
  if (form.remoteNs) body["remote-ns"] = form.remoteNs;
  if (form.maxDepth !== "") body["max-depth"] = Number(form.maxDepth);
  if (form.owner.trim()) body.owner = form.owner.trim();
  if (form.removeVanished) body["remove-vanished"] = true;
  if (form.schedule.trim()) body.schedule = form.schedule.trim();
  if (!form.local && form.rate.trim()) {
    body[rateKey(form.direction)] = form.rate.trim();
  }
  if (form.comment.trim()) body.comment = form.comment.trim();
  if (form.id.trim()) body.job_id = form.id.trim();
  if (form.transferLast !== "") {
    body["transfer-last"] = Number(form.transferLast);
  }
  if (form.workerThreads !== "") {
    body["worker-threads"] = Number(form.workerThreads);
  }
  if (form.resyncCorrupt && form.direction === "pull") {
    body["resync-corrupt"] = true;
  }
  if (form.encryptedOnly) body["encrypted-only"] = true;
  if (form.verifiedOnly) body["verified-only"] = true;
  if (form.runOnMount) body["run-on-mount"] = true;
  if (form.runOnMount && form.unmountOnDone) body["unmount-on-done"] = true;
  if (form.direction === "push" && form.activeKey !== "") {
    body["active-encryption-key"] = form.activeKey;
  }
  if (form.associatedKeys.length > 0) {
    body["associated-key"] = form.associatedKeys;
  }
  const filters = printGroupFilters(form.groupFilters);
  if (filters.length > 0) body["group-filter"] = filters;
  return body;
}

type TextOption =
  | "active-encryption-key"
  | "remote"
  | "owner"
  | "schedule"
  | "comment"
  | "rate-in"
  | "rate-out"
  | "ns"
  | "remote-ns";

/** A text option's move: the trimmed text, or delete when it was emptied. */
function moveText(
  change: SyncJobChange,
  cleared: SyncJobDeletable[],
  key: TextOption,
  was: string,
  now: string,
) {
  const next = now.trim();
  if (next === was.trim()) return;
  if (next === "") cleared.push(key);
  else change[key] = next;
}

type CountOption = "max-depth" | "transfer-last" | "worker-threads";

/** A count's move: the number, or delete when it was emptied. */
function moveCount(
  change: SyncJobChange,
  cleared: SyncJobDeletable[],
  key: CountOption,
  was: string,
  now: string,
) {
  if (now === was) return;
  if (now === "") cleared.push(key);
  else change[key] = Number(now);
}

/**
 * What a job's fields change from `opened`, the configuration the editor was
 * read with: each option that moved, and those emptied as delete (PBS's editor
 * deletes an emptied comment, schedule, owner, rate, remote, count, a cleared
 * Run on Mount or Unmount when done, and an emptied group filter). The
 * datastore, the direction and the id are a new job's only.
 */
export function syncJobChange(
  opened: PBSSyncJobConfig,
  form: SyncJobForm,
): SyncJobChange {
  const was = syncJobForm(opened);
  const change: SyncJobChange = {};
  const cleared: SyncJobDeletable[] = [];
  moveText(
    change,
    cleared,
    "remote",
    was.remote,
    form.local ? "" : form.remote,
  );
  if (form.remoteStore.trim() !== was.remoteStore) {
    change["remote-store"] = form.remoteStore.trim();
  }
  moveText(change, cleared, "ns", was.ns, form.ns);
  moveText(change, cleared, "remote-ns", was.remoteNs, form.remoteNs);
  moveCount(change, cleared, "max-depth", was.maxDepth, form.maxDepth);
  moveText(change, cleared, "owner", was.owner, form.owner);
  if (form.removeVanished !== was.removeVanished) {
    change["remove-vanished"] = form.removeVanished;
  }
  moveText(change, cleared, "schedule", was.schedule, form.schedule);
  moveText(
    change,
    cleared,
    rateKey(form.direction),
    was.rate,
    form.local ? "" : form.rate,
  );
  moveText(change, cleared, "comment", was.comment, form.comment);
  moveCount(
    change,
    cleared,
    "transfer-last",
    was.transferLast,
    form.transferLast,
  );
  moveCount(
    change,
    cleared,
    "worker-threads",
    was.workerThreads,
    form.workerThreads,
  );
  // Re-sync Corrupt, Encrypted Only and Verified Only are sent as the box is,
  // as PBS's checkboxes send them (resync-corrupt cannot be deleted).
  if (form.resyncCorrupt !== was.resyncCorrupt) {
    change["resync-corrupt"] = form.resyncCorrupt;
  }
  if (form.encryptedOnly !== was.encryptedOnly) {
    change["encrypted-only"] = form.encryptedOnly;
  }
  if (form.verifiedOnly !== was.verifiedOnly) {
    change["verified-only"] = form.verifiedOnly;
  }
  const unmount = form.runOnMount && form.unmountOnDone;
  if (form.runOnMount !== was.runOnMount) {
    if (form.runOnMount) change["run-on-mount"] = true;
    else cleared.push("run-on-mount");
  }
  if (unmount !== was.unmountOnDone) {
    if (unmount) change["unmount-on-done"] = true;
    else cleared.push("unmount-on-done");
  }
  // A pull job has no active key, and the editor does not show one.
  if (form.direction === "push") {
    moveText(
      change,
      cleared,
      "active-encryption-key",
      was.activeKey,
      form.activeKey,
    );
  }
  // The same set in another order is no change.
  const sameKeys =
    [...form.associatedKeys].sort().join("\n") ===
    [...was.associatedKeys].sort().join("\n");
  if (!sameKeys) {
    if (form.associatedKeys.length === 0) cleared.push("associated-key");
    else change["associated-key"] = form.associatedKeys;
  }
  const filters = printGroupFilters(form.groupFilters);
  if (filters.join("\n") !== printGroupFilters(was.groupFilters).join("\n")) {
    if (filters.length === 0) cleared.push("group-filter");
    else change["group-filter"] = filters;
  }
  if (cleared.length > 0) change.delete = cleared;
  return change;
}

/** Whether a change sends nothing. */
export function isEmptySyncJobChange(change: SyncJobChange): boolean {
  return Object.keys(change).every((key) => key === "digest");
}

/**
 * What the table shows of a collected job's configuration (`config`, `{}`
 * until a PBS pass has read it, when the direction is not known either; a
 * replica from before it was collected sends none).
 */
export function syncJobColumns(job: PBSSyncJob) {
  const c: Record<string, unknown> = { ...job.config };
  const text = (key: string) => {
    const v = c[key];
    return typeof v === "string" ? v : "";
  };
  const count = (key: string) => {
    const v = c[key];
    return typeof v === "number" ? v : undefined;
  };
  const filters = c["group-filter"];
  const read = Object.keys(c).length > 0;
  return {
    direction: read
      ? text("sync-direction") === "push"
        ? ("push" as const)
        : ("pull" as const)
      : undefined,
    ns: text("ns"),
    remoteNs: text("remote-ns"),
    maxDepth: count("max-depth"),
    owner: text("owner"),
    groupFilter: Array.isArray(filters)
      ? filters.filter((f): f is string => typeof f === "string")
      : [],
    transferLast: count("transfer-last"),
    /** Its runs delete what the source no longer has: delete:backup's. */
    removeVanished: c["remove-vanished"] === true,
  };
}

/**
 * How long the last run took, in seconds: its end less its task's start, as
 * PBS's SyncView reckons it. Undefined before a first run.
 */
export function lastRunDuration(job: PBSSyncJob): number | undefined {
  if (!job.last_run_endtime) return undefined;
  const start = pbsUpidStart(job.last_run_upid);
  return start === undefined ? undefined : job.last_run_endtime - start;
}

/** A run's duration: seconds under a minute, else formatUptime's. */
export function formatRunDuration(seconds: number | undefined): string {
  if (seconds === undefined || seconds < 0) return "-";
  return seconds < 60 ? `${String(seconds)}s` : formatUptime(seconds);
}

const GROUP_FILTER = /^(?:(exclude|include):)?(type|group|regex):(.*)$/;

/**
 * One of PBS's group filters, `[exclude:|include:]` and `type:<vm|ct|host>`,
 * `group:<type>/<id>` or `regex:<regex>`, read as PBS's editor reads it
 * (www/form/GroupFilter.js), include when it says neither; null for no such
 * form.
 */
export function parseGroupFilter(filter: string): GroupFilterRow | null {
  const m = GROUP_FILTER.exec(filter);
  if (m === null) return null;
  return {
    behavior: m[1] === "exclude" ? "exclude" : "include",
    kind: m[2] === "group" || m[2] === "regex" ? m[2] : "type",
    value: m[3] ?? "",
  };
}

/** A job's filters as rows, in order; one of no known form is left out. */
export function groupFilterRows(filters: readonly string[]): GroupFilterRow[] {
  return filters
    .map(parseGroupFilter)
    .filter((row): row is GroupFilterRow => row !== null);
}

/**
 * The filters the rows stand for, as PBS's editor prints them: the includes
 * plain, then the excludes "exclude:"-prefixed; a row with no value is left
 * out, and each filter is written once.
 */
export function printGroupFilters(rows: readonly GroupFilterRow[]): string[] {
  const filled = rows.filter((row) => row.value !== "");
  const print = (row: GroupFilterRow) =>
    `${row.behavior === "exclude" ? "exclude:" : ""}${row.kind}:${row.value}`;
  return [
    ...new Set([
      ...filled.filter((row) => row.behavior === "include").map(print),
      ...filled.filter((row) => row.behavior === "exclude").map(print),
    ]),
  ];
}

/**
 * The backup groups ("vm/101") of a namespace of a datastore of this server,
 * from its collected snapshots: what a local job's group filter picks from.
 */
export function snapshotGroups(
  snapshots: readonly PBSSnapshot[],
  store: string,
  ns: string,
): string[] {
  const groups = new Set<string>();
  for (const s of snapshots) {
    if (s.datastore === store && s.ns === ns) {
      groups.add(`${s.backup_type}/${s.backup_id}`);
    }
  }
  return [...groups].sort();
}
