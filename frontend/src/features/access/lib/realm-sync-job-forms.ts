import {
  joinRemoveVanished,
  parsePropertyString,
  syncDefaults,
} from "@/components/realms/realm-forms";
import type {
  RealmSyncJob,
  RealmSyncJobBody,
} from "../api/realm-sync-job-queries";

/** Proxmox's default schedule for a new job is none: the editor asks for one. */
export interface JobDraft {
  realm: string;
  schedule: string;
  enabled: boolean;
  scope: "" | "users" | "groups" | "both";
  /** "" is Proxmox's default, yes. */
  enableNew: "" | "true" | "false";
  removeVanished: Set<string>;
  comment: string;
}

function scopeOf(value: string | undefined): JobDraft["scope"] {
  return value === "users" || value === "groups" || value === "both"
    ? value
    : "";
}

export function jobDraft(job: RealmSyncJob | null): JobDraft {
  return {
    realm: job?.realm ?? "",
    schedule: job?.schedule ?? "",
    enabled: job?.enabled !== false,
    scope: scopeOf(job?.scope),
    enableNew:
      job?.["enable-new"] === undefined
        ? ""
        : job["enable-new"]
          ? "true"
          : "false",
    removeVanished: new Set(
      (job?.["remove-vanished"] ?? "")
        .split(";")
        .filter((o) => o !== "" && o !== "none"),
    ),
    comment: job?.comment ?? "",
  };
}

/** A new job takes a realm's own defaults for the three sync options. */
export function draftWithDefaults(
  draft: JobDraft,
  realm: string,
  options: string | undefined,
): JobDraft {
  const defaults = syncDefaults(options);
  return {
    ...draft,
    realm,
    scope: scopeOf(parsePropertyString(options).get("scope")),
    enableNew: defaults.enableNew,
    removeVanished: defaults.removeVanished,
  };
}

/** Whether the job removes anything when it runs. */
export const jobRemoves = (draft: JobDraft) => draft.removeVanished.size > 0;

/** The body of a new job, as Proxmox's editor sends it: Remove vanished always, none when empty. */
export function jobCreateBody(id: string, draft: JobDraft): RealmSyncJobBody {
  const body: RealmSyncJobBody = {
    job_id: id,
    realm: draft.realm,
    schedule: draft.schedule.trim(),
    scope: draft.scope,
    "remove-vanished": jobRemoves(draft)
      ? joinRemoveVanished(draft.removeVanished)
      : "none",
  };
  if (!draft.enabled) body["enabled"] = false;
  if (draft.enableNew !== "") body["enable-new"] = draft.enableNew === "true";
  if (draft.comment.trim() !== "") body["comment"] = draft.comment.trim();
  return body;
}

/** An edit: only what moved, an emptied comment or a defaulted Enable new as delete. */
export function jobChangeBody(
  job: RealmSyncJob,
  draft: JobDraft,
): RealmSyncJobBody {
  const before = jobDraft(job);
  const body: RealmSyncJobBody = {};
  const clear: string[] = [];
  if (draft.schedule.trim() !== before.schedule)
    body["schedule"] = draft.schedule.trim();
  if (draft.scope !== before.scope) body["scope"] = draft.scope;
  if (draft.enabled !== before.enabled) body["enabled"] = draft.enabled;
  if (
    joinRemoveVanished(draft.removeVanished) !==
    joinRemoveVanished(before.removeVanished)
  ) {
    body["remove-vanished"] = jobRemoves(draft)
      ? joinRemoveVanished(draft.removeVanished)
      : "none";
  }
  if (draft.enableNew !== before.enableNew) {
    if (draft.enableNew === "") clear.push("enable-new");
    else body["enable-new"] = draft.enableNew === "true";
  }
  if (draft.comment.trim() !== before.comment) {
    if (draft.comment.trim() === "") clear.push("comment");
    else body["comment"] = draft.comment.trim();
  }
  if (clear.length > 0) body["delete"] = clear;
  return body;
}

/** The options a Run Now sends the realm's sync: the job's own, as Proxmox's button does. */
export function jobRunBody(job: RealmSyncJob) {
  return {
    ...(job.scope !== undefined && job.scope !== ""
      ? { scope: job.scope }
      : {}),
    // A job that names none leaves it to the realm's own default, as Proxmox does.
    ...(job["enable-new"] !== undefined
      ? { enable_new: job["enable-new"] }
      : {}),
    remove_vanished:
      job["remove-vanished"] === undefined || job["remove-vanished"] === ""
        ? "none"
        : job["remove-vanished"],
    dry_run: false,
  };
}
