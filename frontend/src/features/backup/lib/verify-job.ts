import i18n from "@/lib/i18n";
import { checkInteger } from "@/lib/field-checks";
import type {
  PBSVerifyJobConfig,
  VerifyJobChange,
  VerifyJobCreate,
} from "../types/pbs-jobs";
import { pbsUpidStart } from "./pbs-live-tasks";

/*
 * A PBS verify job as PBS's own editor holds it (www/window/VerifyJobEdit.js),
 * and what its Add and Edit send: a new job its options, an edit only what
 * moved from the read it opened with, an emptied option as a delete.
 */

/** PBS's PROXMOX_SAFE_ID (www/Utils.js SAFE_ID_RE), a job id's characters. */
const SAFE_ID = /^[A-Za-z0-9_][A-Za-z0-9._-]*$/;

export interface VerifyJobDraft {
  /** A new job's id; empty is PBS's Autogenerate. */
  jobId: string;
  store: string;
  /** "" is the root namespace. */
  ns: string;
  /** "" is Full. */
  maxDepth: string;
  /** Off is PBS's "none (disabled)": the job runs only when run now. */
  scheduled: boolean;
  schedule: string;
  ignoreVerified: boolean;
  /** Days; "" is never. Sent only with ignoreVerified, as PBS's field is. */
  outdatedAfter: string;
  comment: string;
  /** "" is the datastore's default. */
  readThreads: string;
  verifyThreads: string;
}

/** A new job, as PBS's Add opens one: daily, Skip Verified, re-verified after 30 days. */
export function newVerifyJobDraft(store: string): VerifyJobDraft {
  return {
    jobId: "",
    store,
    ns: "",
    maxDepth: "",
    scheduled: true,
    schedule: "daily",
    ignoreVerified: true,
    outdatedAfter: "30",
    comment: "",
    readThreads: "",
    verifyThreads: "",
  };
}

const text = (n: number | undefined) => (n === undefined ? "" : String(n));

/** The draft a job opens with: each option as PBS holds it, blank where it is unset. */
export function verifyJobDraft(config: PBSVerifyJobConfig): VerifyJobDraft {
  return {
    jobId: config.id,
    store: config.store,
    ns: config.ns ?? "",
    maxDepth: text(config["max-depth"]),
    scheduled: (config.schedule ?? "") !== "",
    schedule: config.schedule ?? "daily",
    ignoreVerified: config["ignore-verified"] ?? true,
    outdatedAfter: text(config["outdated-after"]),
    comment: config.comment ?? "",
    readThreads: text(config["read-threads"]),
    verifyThreads: text(config["verify-threads"]),
  };
}

export type VerifyJobErrors = Partial<
  Record<
    | "jobId"
    | "store"
    | "maxDepth"
    | "schedule"
    | "outdatedAfter"
    | "comment"
    | "readThreads"
    | "verifyThreads",
    string
  >
>;

/** A job's comment, as PBS's API holds it: one line of up to 128 characters. */
export function checkJobComment(comment: string): string | undefined {
  // eslint-disable-next-line no-control-regex -- PBS refuses a control character.
  return comment.length > 128 || /[\u0000-\u001f\u007f]/.test(comment)
    ? i18n.t("backup:verifyJobs.commentInvalid")
    : undefined;
}

/** A new job's id: empty, or PBS's job id (3 to 32 safe characters). */
export function checkJobId(id: string): string | undefined {
  const value = id.trim();
  return value === "" ||
    (SAFE_ID.test(value) && value.length >= 3 && value.length <= 32)
    ? undefined
    : i18n.t("backup:verifyJobs.jobIdInvalid");
}

/** What PBS's editor refuses; undefined when there is nothing to say. */
export function checkVerifyJob(
  draft: VerifyJobDraft,
  creating: boolean,
): VerifyJobErrors | undefined {
  const errors: VerifyJobErrors = {};
  const integer = (
    key: keyof VerifyJobErrors,
    value: string,
    min: number,
    max: number,
  ) => {
    const checked = checkInteger(value, min, max);
    if (!checked.ok) errors[key] = checked.error;
  };
  if (creating) {
    const id = checkJobId(draft.jobId);
    if (id) errors.jobId = id;
    if (draft.store === "") {
      errors.store = i18n.t("backup:verifyJobs.storeRequired");
    }
  }
  integer("maxDepth", draft.maxDepth, 0, 7);
  if (draft.scheduled && draft.schedule.trim() === "") {
    errors.schedule = i18n.t("backup:verifyJobs.scheduleRequired");
  }
  if (draft.ignoreVerified) {
    integer("outdatedAfter", draft.outdatedAfter, 1, Infinity);
  }
  const comment = checkJobComment(draft.comment);
  if (comment) errors.comment = comment;
  integer("readThreads", draft.readThreads, 1, 32);
  integer("verifyThreads", draft.verifyThreads, 1, 32);
  return Object.keys(errors).length > 0 ? errors : undefined;
}

/** A number field's value: undefined when it is blank. */
function numberOf(value: string): number | undefined {
  return value.trim() === "" ? undefined : Number(value.trim());
}

/** A new job's body, as PBS's Add sends it: Skip Verified either way, every option set. */
export function verifyJobCreateBody(draft: VerifyJobDraft): VerifyJobCreate {
  const body: VerifyJobCreate = {
    store: draft.store,
    "ignore-verified": draft.ignoreVerified,
  };
  const id = draft.jobId.trim();
  if (id !== "") body.job_id = id;
  if (draft.ns !== "") body.ns = draft.ns;
  const schedule = draft.schedule.trim();
  if (draft.scheduled && schedule !== "") body.schedule = schedule;
  const comment = draft.comment.trim();
  if (comment !== "") body.comment = comment;
  const numbers = {
    "max-depth": numberOf(draft.maxDepth),
    "outdated-after": draft.ignoreVerified
      ? numberOf(draft.outdatedAfter)
      : undefined,
    "read-threads": numberOf(draft.readThreads),
    "verify-threads": numberOf(draft.verifyThreads),
  };
  for (const [key, value] of Object.entries(numbers)) {
    if (value !== undefined) body[key as keyof typeof numbers] = value;
  }
  return body;
}

/** One option's change: set when it moved, delete when it was emptied. */
export function optionChange(
  change: Record<string, unknown> & { delete?: string[] },
  key: string,
  opened: string | number | undefined,
  next: string | number | undefined,
) {
  if (next === opened) return;
  if (next === undefined) change.delete = [...(change.delete ?? []), key];
  else change[key] = next;
}

/** An edit's body: what moved from the job it opened with, and what was emptied. */
export function verifyJobChange(
  opened: PBSVerifyJobConfig,
  draft: VerifyJobDraft,
): VerifyJobChange {
  const change: VerifyJobChange = {};
  const textOf = (value: string) =>
    value.trim() === "" ? undefined : value.trim();
  const sink = change as Record<string, unknown> & { delete?: string[] };
  optionChange(sink, "ns", opened.ns || undefined, draft.ns || undefined);
  optionChange(
    sink,
    "max-depth",
    opened["max-depth"],
    numberOf(draft.maxDepth),
  );
  optionChange(
    sink,
    "schedule",
    opened.schedule || undefined,
    draft.scheduled ? textOf(draft.schedule) : undefined,
  );
  if (draft.ignoreVerified !== (opened["ignore-verified"] ?? true)) {
    change["ignore-verified"] = draft.ignoreVerified;
  }
  // PBS's Re-Verify After is off without Skip Verified, and sends nothing.
  if (draft.ignoreVerified) {
    optionChange(
      sink,
      "outdated-after",
      opened["outdated-after"],
      numberOf(draft.outdatedAfter),
    );
  }
  optionChange(
    sink,
    "comment",
    opened.comment?.trim() || undefined,
    textOf(draft.comment),
  );
  optionChange(
    sink,
    "read-threads",
    opened["read-threads"],
    numberOf(draft.readThreads),
  );
  optionChange(
    sink,
    "verify-threads",
    opened["verify-threads"],
    numberOf(draft.verifyThreads),
  );
  return change;
}

/** Whether a change sends nothing. */
export function isEmptyJobChange(change: object): boolean {
  return Object.keys(change).length === 0;
}

/**
 * How long a job's last run took, as PBS's job views reckon it
 * (www/config/VerifyView.js): its end less its UPID's start; undefined
 * before a first run.
 */
export function lastRunSeconds(
  endtime: number | undefined,
  upid: string | undefined,
): number | undefined {
  if (!endtime) return undefined;
  const start = pbsUpidStart(upid ?? "");
  return start === undefined ? undefined : endtime - start;
}

/**
 * A duration as PBS words it (widget-toolkit Utils.js format_duration_human):
 * "1h 2m 3.5s", no seconds from a day up, no minutes from a year, "<0.1s".
 */
export function formatRunDuration(seconds: number): string {
  if (seconds <= 0.1) return "<0.1s";
  const s = Number((seconds % 60).toFixed(1));
  let rest = Math.trunc(seconds / 60);
  const m = rest % 60;
  rest = Math.trunc(rest / 60);
  const h = rest % 24;
  rest = Math.trunc(rest / 24);
  const d = rest % 365;
  const y = Math.trunc(rest / 365);
  const parts: string[] = [];
  const add = (n: number, unit: string) => {
    if (n > 0) parts.push(`${String(n)}${unit}`);
    return n > 0;
  };
  const addMinutes = !add(y, "y");
  const addSeconds = !add(d, "d");
  add(h, "h");
  if (addMinutes) {
    add(m, "m");
    if (addSeconds) add(s, "s");
  }
  return parts.join(" ");
}
