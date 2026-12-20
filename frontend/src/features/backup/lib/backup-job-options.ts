import { checkInteger } from "@/features/clusters/lib/node-options";
import { serializePropString } from "@/features/clusters/lib/prop-string";
import i18n from "@/lib/i18n";
import {
  isNodePVEAtLeast,
  isPVEAtLeast,
  isPVEVersionKnown,
  PVE_FEATURES,
  PVE_NODE_FEATURES,
} from "@/lib/pve-version";
import type {
  BackupJob,
  BackupJobParams,
  BackupJobPropertyObject,
} from "../types/backup";
import { RETENTION_KEYS } from "./prune-summary";
import {
  checkRetention,
  retentionFromProps,
  retentionText,
  type RetentionErrors,
  type RetentionKey,
} from "./retention";

/*
 * The options of Proxmox VE's backup job editor beyond its General tab
 * (pve-manager www/manager6/dc/Backup.js and panel/Backup*.js): as the job
 * dialog holds them while they are edited, the checks Proxmox's own editor
 * makes, and what a save sends. A save sends only what changed, so a job's
 * other options, and a cluster too old for one, never see a key nobody asked
 * for; what is emptied goes to `delete`.
 */

export type NotifyMode = "notification-system" | "legacy-sendmail" | "none";
export type MailWhen = "always" | "failure";
export type { RetentionKey };
export type ChangeDetection = "" | "legacy" | "data" | "metadata";

export interface BackupJobOptionsDraft {
  notify: NotifyMode;
  mailto: string;
  mailWhen: MailWhen;
  keepAll: boolean;
  keep: Record<RetentionKey, string>;
  /** The notes as the text area shows them: line breaks, not `\n`. */
  notes: string;
  /** Create only; blank lets Nexara name the job. */
  jobId: string;
  bwlimit: string;
  zstd: string;
  maxWorkers: string;
  /** performance's keys the dialog does not show (pbs-entries-max), sent back as they were. */
  performanceOther: BackupJobPropertyObject;
  fleecing: boolean;
  fleecingStorage: string;
  repeatMissed: boolean;
  changeDetection: ChangeDetection;
}

/**
 * The variables Proxmox fills into a notes template (PVE.Utils.notesTemplateVars),
 * uid from pve-manager 9.2.33 (PVE_NODE_FEATURES.BACKUP_NOTES_UID).
 */
const NOTES_TEMPLATE_VARIABLES = [
  "cluster",
  "guestname",
  "node",
  "uid",
  "vmid",
] as const;

/** The variables to offer: uid only where every node fills it in. */
export function notesTemplateVariables(
  support: Pick<BackupJobOptionSupport, "notesUid">,
): string[] {
  return NOTES_TEMPLATE_VARIABLES.filter(
    (v) => v !== "uid" || support.notesUid,
  );
}

/**
 * Whether notes using {{uid}} fail a backup somewhere: vzdump refuses a variable
 * it does not know, at each run on each node (PVE/VZDump.pm).
 */
export function notesUidFailsSomewhere(
  notes: string,
  support: Pick<BackupJobOptionSupport, "notesUidOlderNode">,
): boolean {
  return support.notesUidOlderNode && notes.includes("{{uid}}");
}

/** Proxmox's editor caps the text here, which keeps it within the API's 1024 escaped. */
export const NOTES_TEMPLATE_MAX = 512;

const NO_JOB: BackupJob = { id: "", type: "vzdump" };

/** pve-configid, capped where Proxmox's own job routes stop addressing an id. */
const JOB_ID = /^[A-Za-z][A-Za-z0-9_-]{1,49}$/;

/** PVE.Utils.escapeNotesTemplate: the API takes the notes on one line. */
export function escapeNotesTemplate(text: string): string {
  return text.replace(/\\|\n/g, (m) => (m === "\\" ? "\\\\" : "\\n"));
}

/** PVE.Utils.unEscapeNotesTemplate. */
export function unescapeNotesTemplate(stored: string): string {
  return stored.replace(/\\\\|\\n/g, (m) => (m === "\\\\" ? "\\" : "\n"));
}

/**
 * Which notification a job gets. "auto", or no mode, is sendmail when the job
 * names recipients and the notification system when it does not — the mapping
 * Proxmox's own editor makes (panel/BackupNotificationOptions.js).
 */
export function notifyModeOf(
  job: Pick<BackupJob, "notification-mode" | "mailto">,
): NotifyMode {
  switch (job["notification-mode"]) {
    case "notification-system":
    case "legacy-sendmail":
    case "none":
      return job["notification-mode"];
    default:
      return (job.mailto ?? "") !== ""
        ? "legacy-sendmail"
        : "notification-system";
  }
}

function changeDetectionOf(mode: string | undefined): ChangeDetection {
  return mode === "legacy" || mode === "data" || mode === "metadata"
    ? mode
    : "";
}

/**
 * The draft a dialog opens with: the job's options, or for a new job none
 * but Proxmox's own notes default. A stored keep count of 0 keeps nothing and
 * opens blank.
 */
export function draftFromJob(
  job: BackupJob | undefined,
): BackupJobOptionsDraft {
  const stored = job ?? NO_JOB;
  const retention = stored["prune-backups"] ?? {};
  const { "max-workers": maxWorkers = "", ...performanceOther } =
    stored.performance ?? {};
  const { keepAll, keep } = retentionFromProps(retention);
  return {
    notify: notifyModeOf(stored),
    mailto: stored.mailto ?? "",
    mailWhen: stored.mailnotification === "failure" ? "failure" : "always",
    keepAll,
    keep,
    notes:
      job === undefined
        ? "{{guestname}}"
        : unescapeNotesTemplate(stored["notes-template"] ?? ""),
    jobId: "",
    bwlimit: stored.bwlimit === undefined ? "" : String(stored.bwlimit),
    zstd: stored.zstd === undefined ? "" : String(stored.zstd),
    maxWorkers,
    performanceOther,
    fleecing: stored.fleecing?.["enabled"] === "1",
    fleecingStorage: stored.fleecing?.["storage"] ?? "",
    repeatMissed: stored["repeat-missed"] === true,
    changeDetection: changeDetectionOf(stored["pbs-change-detection-mode"]),
  };
}

/** Which options the cluster's release has; one a job already holds is offered whatever it says. */
export interface BackupJobOptionSupport {
  notificationMode: boolean;
  /** Notify none: every node's pve-manager has it. */
  notifyNone: boolean;
  performance: boolean;
  fleecing: boolean;
  changeDetection: boolean;
  /** The notes' {{uid}}: every node's pve-manager fills it in. */
  notesUid: boolean;
  /** Some node is known to run an older one, where notes using {{uid}} fail the backup. */
  notesUidOlderNode: boolean;
}

/**
 * Retention, notes and repeat-missed predate Proxmox VE 8 and are always
 * offered. An unknown release offers everything: Proxmox refuses a key it
 * lacks with its own message. Notify none and the notes' uid came in 9.2 patch
 * releases, which only the nodes' own versions tell (nodeVersions, the
 * pve-manager strings): a job's, or the guest's node for Back up now.
 */
export function backupJobOptionSupport(
  pveVersion: string,
  job: BackupJob | undefined,
  nodeVersions: readonly string[],
): BackupJobOptionSupport {
  const offered = (min: string, held: boolean) =>
    held || !isPVEVersionKnown(pveVersion) || isPVEAtLeast(pveVersion, min);
  return {
    notificationMode: offered(
      PVE_FEATURES.BACKUP_NOTIFICATION_MODE,
      job?.["notification-mode"] !== undefined,
    ),
    notifyNone:
      job?.["notification-mode"] === "none" ||
      (nodeVersions.length > 0 &&
        nodeVersions.every((v) =>
          isNodePVEAtLeast(v, PVE_NODE_FEATURES.BACKUP_NOTIFY_NONE),
        )),
    performance: offered(
      PVE_FEATURES.BACKUP_PERFORMANCE,
      job?.performance?.["max-workers"] !== undefined,
    ),
    fleecing: offered(
      PVE_FEATURES.BACKUP_FLEECING,
      job?.fleecing !== undefined,
    ),
    changeDetection: offered(
      PVE_FEATURES.BACKUP_CHANGE_DETECTION,
      job?.["pbs-change-detection-mode"] !== undefined,
    ),
    // A node of unknown version counts as older, as for notifyNone: offering
    // {{uid}} to a node that lacks it fails the backups.
    notesUid:
      nodeVersions.length > 0 &&
      nodeVersions.every((v) =>
        isNodePVEAtLeast(v, PVE_NODE_FEATURES.BACKUP_NOTES_UID),
      ),
    notesUidOlderNode: nodeVersions.some(
      (v) => !isNodePVEAtLeast(v, PVE_NODE_FEATURES.BACKUP_NOTES_UID),
    ),
  };
}

export interface BackupJobOptionErrors {
  keep?: RetentionErrors;
  notes?: string;
  jobId?: string;
  bwlimit?: string;
  zstd?: string;
  maxWorkers?: string;
  fleecingStorage?: string;
}

/** The bounds Proxmox's own editor holds these fields to. */
export function checkBackupJobOptions(
  draft: BackupJobOptionsDraft,
  isCreate: boolean,
): BackupJobOptionErrors {
  const errors: BackupJobOptionErrors = {};
  const integer = (text: string, min: number, max: number) => {
    const checked = checkInteger(text, min, max);
    return checked.ok ? null : checked.error;
  };
  const keep = checkRetention(draft);
  if (keep !== undefined) errors.keep = keep;
  if (draft.notes.length > NOTES_TEMPLATE_MAX) {
    errors.notes = i18n.t("backup:backupJobDialog.errors.notes", {
      max: NOTES_TEMPLATE_MAX,
    });
  }
  const jobId = draft.jobId.trim();
  if (isCreate && jobId !== "" && !JOB_ID.test(jobId)) {
    errors.jobId = i18n.t("backup:backupJobDialog.errors.jobId");
  }
  const bwlimit = integer(draft.bwlimit, 0, Infinity);
  if (bwlimit !== null) errors.bwlimit = bwlimit;
  const zstd = integer(draft.zstd, 0, Infinity);
  if (zstd !== null) errors.zstd = zstd;
  const maxWorkers = integer(draft.maxWorkers, 1, 256);
  if (maxWorkers !== null) errors.maxWorkers = maxWorkers;
  if (draft.fleecing && draft.fleecingStorage === "") {
    errors.fleecingStorage = i18n.t(
      "backup:backupJobDialog.errors.fleecingStorage",
    );
  }
  return errors;
}

/** The number a field holds, as text, or "" when it is blank or not one. */
function integerText(text: string, min: number, max: number): string {
  const checked = checkInteger(text, min, max);
  return checked.ok && checked.value !== null ? String(checked.value) : "";
}

function performanceText(draft: BackupJobOptionsDraft): string {
  return serializePropString({
    "max-workers": integerText(draft.maxWorkers, 1, 256),
    ...draft.performanceOther,
  });
}

function fleecingText(draft: BackupJobOptionsDraft): string {
  return draft.fleecing
    ? serializePropString({ enabled: "1", storage: draft.fleecingStorage })
    : "";
}

/**
 * What a save sends for these options: each one that differs from the job as
 * the dialog opened it — on a create, each one set — and, on an update,
 * `delete` naming the ones emptied. performance goes back whole, the keys the
 * dialog does not show included, because Proxmox replaces it whole.
 */
export function changedBackupJobOptions(
  opened: BackupJob | undefined,
  draft: BackupJobOptionsDraft,
  support: BackupJobOptionSupport,
): BackupJobParams {
  const was = draftFromJob(opened ?? NO_JOB);
  const body: BackupJobParams = {};
  const clear: string[] = [];
  const settle = (
    key: string,
    before: string,
    now: string,
    put: (value: string) => void,
  ) => {
    if (now === before) return;
    if (now === "") clear.push(key);
    else put(now);
  };

  if (support.notificationMode && draft.notify !== was.notify) {
    body["notification-mode"] = draft.notify;
  } else if (
    support.notificationMode &&
    draft.notify === "legacy-sendmail" &&
    opened?.["notification-mode"] !== "legacy-sendmail" &&
    draft.mailto.trim() === ""
  ) {
    // A job naming no mode emails only while it has recipients ("auto");
    // cleared, it would quietly move to the notification system, so the mode
    // it showed is sent along.
    body["notification-mode"] = "legacy-sendmail";
  }
  // Before notification modes, recipients were the only setting there was.
  if (draft.notify === "legacy-sendmail" || !support.notificationMode) {
    settle("mailto", was.mailto.trim(), draft.mailto.trim(), (v) => {
      body.mailto = v;
    });
    if (draft.mailWhen !== was.mailWhen) body.mailnotification = draft.mailWhen;
  }
  settle("prune-backups", retentionText(was), retentionText(draft), (v) => {
    body["prune-backups"] = v;
  });
  settle("notes-template", was.notes, draft.notes, (v) => {
    body["notes-template"] = escapeNotesTemplate(v);
  });
  settle(
    "bwlimit",
    integerText(was.bwlimit, 0, Infinity),
    integerText(draft.bwlimit, 0, Infinity),
    (v) => {
      body.bwlimit = Number(v);
    },
  );
  settle(
    "zstd",
    integerText(was.zstd, 0, Infinity),
    integerText(draft.zstd, 0, Infinity),
    (v) => {
      body.zstd = Number(v);
    },
  );
  settle("performance", performanceText(was), performanceText(draft), (v) => {
    body.performance = v;
  });
  settle("fleecing", fleecingText(was), fleecingText(draft), (v) => {
    body.fleecing = v;
  });
  if (draft.repeatMissed !== was.repeatMissed) {
    if (draft.repeatMissed) body["repeat-missed"] = 1;
    else clear.push("repeat-missed");
  }
  settle(
    "pbs-change-detection-mode",
    was.changeDetection,
    draft.changeDetection,
    (v) => {
      body["pbs-change-detection-mode"] = v;
    },
  );

  if (opened === undefined) {
    const jobId = draft.jobId.trim();
    if (jobId !== "") body.job_id = jobId;
  } else if (clear.length > 0) {
    body.delete = clear;
  }
  return body;
}

/** A job's retention in a few words: its counts, keep all, or the storage's. */
export function retentionSummary(job: BackupJob): string {
  const retention = job["prune-backups"];
  if (retention === undefined) return "Storage default";
  const counts = RETENTION_KEYS.flatMap(([key, word]) => {
    const count = retention[key];
    return count === undefined || count === "0" ? [] : [`${word} ${count}`];
  });
  return counts.length > 0 ? `Keep ${counts.join(", ")}` : "Keep all";
}

/** Who hears about a job's runs, in a few words. */
export function notificationSummary(job: BackupJob): string {
  switch (notifyModeOf(job)) {
    case "none":
      return "None";
    case "legacy-sendmail": {
      const to = job.mailto ?? "";
      if (to === "") return "None (sendmail, no recipients)";
      const when = job.mailnotification === "failure" ? "on failure" : "always";
      return `Email to ${to}, ${when}`;
    }
    default:
      return "Notification system";
  }
}

/** The job options Proxmox's own job editor does not show. */
const OTHER_JOB_OPTIONS = [
  "exclude-path",
  "ionice",
  "lockwait",
  "stopwait",
  "pigz",
  "stdexcludes",
  "protected",
  "remove",
  "quiet",
  "stop",
  "tmpdir",
  "dumpdir",
  "script",
] as const;

/**
 * Those of them a job sets, each under Proxmox's name and as Proxmox writes it
 * ("ionice 5", "remove 0"), the excluded paths on one line.
 */
export function backupJobOtherOptions(job: BackupJob): string[] {
  return OTHER_JOB_OPTIONS.flatMap((key) => {
    const value = job[key];
    if (value === undefined || (Array.isArray(value) && value.length === 0)) {
      return [];
    }
    const text = Array.isArray(value)
      ? value.join(", ")
      : typeof value === "boolean"
        ? value
          ? "1"
          : "0"
        : String(value);
    return [`${key} ${text}`];
  });
}
