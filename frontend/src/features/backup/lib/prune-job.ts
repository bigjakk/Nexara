import i18n from "@/lib/i18n";
import { checkInteger } from "@/lib/field-checks";
import type { PBSPruneJob } from "../types/backup";
import type {
  PBSPruneJobConfig,
  PruneJobChange,
  PruneJobCreate,
} from "../types/pbs-jobs";
import { maxDepthLimit } from "./pbs-namespace";
import { RETENTION_KEYS } from "./prune-summary";
import {
  checkRetention,
  retentionFromProps,
  type RetentionDraft,
  type RetentionErrors,
} from "./retention";
import { checkJobComment, checkJobId, optionChange } from "./verify-job";

/*
 * A PBS prune job as PBS's own editor holds it (www/window/PruneJobEdit.js),
 * and what its Add and Edit send: a new job its options, an edit only what
 * moved from the read it opened with, an emptied option as a delete.
 * Enabled is PBS's disable, inverted.
 */

export interface PruneJobDraft {
  /** A new job's id; empty is PBS's Autogenerate. */
  jobId: string;
  store: string;
  /** "" is the root namespace. */
  ns: string;
  /** "" is Full. */
  maxDepth: string;
  schedule: string;
  enabled: boolean;
  /** The keep counts; Keep all is never set (PBS's prune options have none). */
  retention: RetentionDraft;
  comment: string;
}

/** A job's keep counts as RetentionFields holds them, blank where unset. */
function retentionOf(job: Partial<PBSPruneJobConfig>): RetentionDraft {
  return retentionFromProps(
    Object.fromEntries(
      RETENTION_KEYS.flatMap(([key]) => {
        const count = job[key];
        return count === undefined ? [] : [[key, String(count)]];
      }),
    ),
  );
}

/** A new job, as PBS's Add opens one: hourly, enabled, no keep count. */
export function newPruneJobDraft(store: string): PruneJobDraft {
  return {
    jobId: "",
    store,
    ns: "",
    maxDepth: "",
    schedule: "hourly",
    enabled: true,
    retention: retentionOf({}),
    comment: "",
  };
}

/** The draft a job opens with: each option as PBS holds it, blank where it is unset. */
export function pruneJobDraft(config: PBSPruneJobConfig): PruneJobDraft {
  const depth = config["max-depth"];
  return {
    jobId: config.id,
    store: config.store,
    ns: config.ns ?? "",
    maxDepth: depth === undefined ? "" : String(depth),
    schedule: config.schedule,
    enabled: !(config.disable ?? false),
    retention: retentionOf(config),
    comment: config.comment ?? "",
  };
}

export type PruneJobErrors = Partial<
  Record<"jobId" | "store" | "maxDepth" | "schedule" | "comment", string>
> & { keep?: RetentionErrors };

/**
 * What PBS's editor refuses: the schedule is required, the depth reaches no
 * further than 7 levels below the root (NamespaceMaxDepthReduced), and each
 * keep count is at least 1.
 */
export function checkPruneJob(
  draft: PruneJobDraft,
  creating: boolean,
): PruneJobErrors | undefined {
  const errors: PruneJobErrors = {};
  if (creating) {
    const id = checkJobId(draft.jobId);
    if (id) errors.jobId = id;
    if (draft.store === "") {
      errors.store = i18n.t("backup:verifyJobs.storeRequired");
    }
  }
  const depth = checkInteger(draft.maxDepth, 0, maxDepthLimit(draft.ns));
  if (!depth.ok) errors.maxDepth = depth.error;
  if (draft.schedule.trim() === "") {
    errors.schedule = i18n.t("backup:verifyJobs.scheduleRequired");
  }
  const comment = checkJobComment(draft.comment);
  if (comment) errors.comment = comment;
  const keep = checkRetention(draft.retention);
  if (keep) errors.keep = keep;
  return Object.keys(errors).length > 0 ? errors : undefined;
}

/** A number field's value: undefined when it is blank. */
function numberOf(value: string): number | undefined {
  return value.trim() === "" ? undefined : Number(value.trim());
}

/** A new job's body, as PBS's Add sends it: disable either way, every option set. */
export function pruneJobCreateBody(draft: PruneJobDraft): PruneJobCreate {
  const body: PruneJobCreate = {
    store: draft.store,
    schedule: draft.schedule.trim(),
    disable: !draft.enabled,
  };
  const id = draft.jobId.trim();
  if (id !== "") body.job_id = id;
  if (draft.ns !== "") body.ns = draft.ns;
  const depth = numberOf(draft.maxDepth);
  if (depth !== undefined) body["max-depth"] = depth;
  for (const [key] of RETENTION_KEYS) {
    const count = numberOf(draft.retention.keep[key]);
    if (count !== undefined) body[key] = count;
  }
  const comment = draft.comment.trim();
  if (comment !== "") body.comment = comment;
  return body;
}

/** An edit's body: what moved from the job it opened with, and what was emptied. */
export function pruneJobChange(
  opened: PBSPruneJobConfig,
  draft: PruneJobDraft,
): PruneJobChange {
  const change: PruneJobChange = {};
  const sink = change as Record<string, unknown> & { delete?: string[] };
  optionChange(sink, "ns", opened.ns || undefined, draft.ns || undefined);
  optionChange(
    sink,
    "max-depth",
    opened["max-depth"],
    numberOf(draft.maxDepth),
  );
  const schedule = draft.schedule.trim();
  if (schedule !== opened.schedule) change.schedule = schedule;
  if (!draft.enabled !== (opened.disable ?? false)) {
    change.disable = !draft.enabled;
  }
  for (const [key] of RETENTION_KEYS) {
    optionChange(sink, key, opened[key], numberOf(draft.retention.keep[key]));
  }
  optionChange(
    sink,
    "comment",
    opened.comment?.trim() || undefined,
    draft.comment.trim() || undefined,
  );
  return change;
}

/**
 * Where a job prunes: its datastore, its namespace and how deep below it, as
 * "namespace ns01 of datastore01 alone".
 */
export function pruneJobScope(job: PBSPruneJob): string {
  const where = job.ns
    ? i18n.t("backup:pruneJobs.runNamespace", { ns: job.ns, store: job.store })
    : i18n.t("backup:pruneJobs.runRoot", { store: job.store });
  const depth = job["max-depth"];
  const below =
    depth === undefined
      ? i18n.t("backup:pruneJobs.runDepthAll")
      : depth === 0
        ? i18n.t("backup:pruneJobs.runDepthNone")
        : i18n.t("backup:pruneJobs.runDepth", { count: depth });
  return `${where} ${below}`;
}

/** What a job keeps, in the words of the datastore card: "last 5, daily 7"; "" for none. */
export function keepSummary(job: PBSPruneJob): string {
  return RETENTION_KEYS.flatMap(([key, word]) => {
    const count = job[key];
    return count ? [`${word} ${String(count)}`] : [];
  }).join(", ");
}
