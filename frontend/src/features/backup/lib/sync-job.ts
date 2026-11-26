import { formatUptime } from "@/lib/format";
import type { PBSSyncJob } from "../types/backup";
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

/** The Options tab's fields. */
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
  };
}

/** A job's fields, from the configuration it was read with. */
export function syncJobForm(config: PBSSyncJobConfig): SyncJobForm {
  const direction = config["sync-direction"] ?? "pull";
  const depth = config["max-depth"];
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
    maxDepth: depth === undefined ? "" : String(depth),
    removeVanished: config["remove-vanished"] ?? false,
    comment: config.comment ?? "",
  };
}

/** Why the fields cannot be saved yet, or null when they can. */
export function syncJobFormProblem(
  form: SyncJobForm,
): "store" | "remote" | "remoteStore" | null {
  if (form.store === "") return "store";
  if (!form.local && form.remote.trim() === "") return "remote";
  if (form.remoteStore.trim() === "") return "remoteStore";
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
  return body;
}

type TextOption =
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

/**
 * What a job's fields change from `opened`, the configuration the editor was
 * read with: each option that moved, and those emptied as delete (PBS's editor
 * deletes an emptied comment, schedule, owner, rate, remote and max depth). The
 * datastore and the direction are a new job's only.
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
  if (form.maxDepth !== was.maxDepth) {
    if (form.maxDepth === "") cleared.push("max-depth");
    else change["max-depth"] = Number(form.maxDepth);
  }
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
