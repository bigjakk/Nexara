import {
  isDefaultKeySegment,
  joinSegments,
  segment,
  setSegment,
  splitSegments,
} from "@/lib/property-string";
import type {
  DatastoreOptionKey,
  DatastoreOptionsUpdate,
  NotificationMode,
  PBSDatastoreConfig,
} from "../types/pbs-datastore";
import { PBS_FEATURES, pbsOffers } from "./pbs-version";

// What the Configuration card's editors send: only the options the operator
// changed, under PBS's own names, as PBS's own editors do (www/datastore/
// OptionView.js and Notes.js, www/window/GCJobEdit.js, NotifyOptions.js and
// MaintenanceOptions.js), with a property string edited in place: the keys no
// field shows are kept.

/** What one editor changes: the options it sets, and those it clears. */
export type DatastoreOptionsChange = Omit<DatastoreOptionsUpdate, "digest">;

/**
 * A text option's change: the trimmed text when it moved (PBS trims a comment
 * itself), delete when it was emptied, nothing when it stayed.
 */
export function textOptionChange(
  key:
    | "comment"
    | "gc-schedule"
    | "max-snapshot-time-skew"
    | "counter-reset-schedule",
  stored: string | undefined,
  text: string,
): DatastoreOptionsChange {
  const next = text.trim();
  if (next === (stored ?? "").trim()) return {};
  const change: DatastoreOptionsChange = {};
  if (next === "") change.delete = [key];
  else change[key] = next;
  return change;
}

/**
 * A flag's change. PBS's checkboxes clear a flag rather than set it false
 * (deleteDefaultValue): set when turned on, delete when turned off.
 */
export function flagOptionChange(
  key: "verify-new" | "gc-on-unmount",
  stored: boolean | undefined,
  on: boolean,
): DatastoreOptionsChange {
  if (on === (stored ?? false)) return {};
  const change: DatastoreOptionsChange = {};
  if (on) change[key] = true;
  else change.delete = [key];
  return change;
}

/** Each of `keys`' values in a property string, "" for one it leaves out. */
export function readKeys<K extends string>(
  raw: string | undefined,
  keys: readonly K[],
): Record<K, string> {
  const out = Object.fromEntries(keys.map((k) => [k, ""])) as Record<K, string>;
  for (const seg of splitSegments(raw ?? "")) {
    if (seg.key !== null && (keys as readonly string[]).includes(seg.key)) {
      out[seg.key as K] = seg.value;
    }
  }
  return out;
}

/**
 * `raw` with each of `values` that moved written in place, "" removing it (its
 * default), and every other segment kept as it was; "" when nothing is left.
 */
function writeKeys(
  raw: string | undefined,
  values: Record<string, string>,
): string {
  const before = readKeys(raw, Object.keys(values));
  let segs = splitSegments(raw ?? "");
  for (const [key, value] of Object.entries(values)) {
    if (value === before[key]) continue;
    segs = setSegment(
      segs,
      (s) => s.key === key,
      value === "" ? null : `${key}=${value}`,
    );
  }
  return joinSegments(segs);
}

/** The kinds of job a datastore's `notify` names, in PBS's editor's order. */
export const NOTIFY_KINDS = ["verify", "sync", "prune", "gc"] as const;
export type NotifyKind = (typeof NOTIFY_KINDS)[number];

/** When legacy-sendmail mails about a kind of job; "" is PBS's default. */
export type NotifyWhen = "" | "always" | "error" | "never";

export type NotifyChoices = Record<NotifyKind, string>;

/** Each kind's setting in a `notify` string; "" for a kind it leaves out. */
export function parseNotify(notify: string | undefined): NotifyChoices {
  return readKeys(notify, NOTIFY_KINDS);
}

/**
 * `notify` with each kind set as chosen, a kind at its default left out, and
 * every segment no kind owns kept in its place; "" when nothing is left.
 */
export function printNotify(
  stored: string | undefined,
  choices: NotifyChoices,
): string {
  return writeKeys(stored, choices);
}

/**
 * What an unset notification-mode means on a server: notification-system from
 * PBS 4.0.2, legacy-sendmail before.
 */
export function unsetNotificationMode(version: string): NotificationMode {
  return pbsOffers(version, PBS_FEATURES.NOTIFY_SYSTEM_DEFAULT)
    ? "notification-system"
    : "legacy-sendmail";
}

/** What the Notifications editor shows: PBS's NotifyOptions window. */
export interface NotificationsForm {
  /** Absent before PBS 3.2, which has no notification-mode. */
  mode?: NotificationMode;
  /** notify-user: whom legacy-sendmail mails, root@pam when empty. */
  recipient: string;
  choices: NotifyChoices;
}

/**
 * The Notifications editor's change: the mode when it moved (an unset one is
 * read as `version`'s PBS reads it), the recipient as text, and `notify`
 * deleted once every kind is back at its default, as PBS's editor deletes it.
 */
export function notificationsChange(
  stored: PBSDatastoreConfig,
  form: NotificationsForm,
  version: string,
): DatastoreOptionsChange {
  const change: DatastoreOptionsChange = {};
  const deleted: DatastoreOptionKey[] = [];
  const mode = stored["notification-mode"] ?? unsetNotificationMode(version);
  if (form.mode !== undefined && form.mode !== mode) {
    change["notification-mode"] = form.mode;
  }
  const recipient = form.recipient.trim();
  if (recipient !== (stored["notify-user"] ?? "")) {
    if (recipient === "") deleted.push("notify-user");
    else change["notify-user"] = recipient;
  }
  const notify = printNotify(stored.notify, form.choices);
  if (notify !== (stored.notify ?? "")) {
    if (notify === "") deleted.push("notify");
    else change.notify = notify;
  }
  if (deleted.length > 0) change.delete = deleted;
  return change;
}

/** The keys of PBS's Tuning Options editor (OptionView.js). */
export const TUNING_KEYS = [
  "chunk-order",
  "sync-level",
  "gc-atime-safety-check",
  "gc-atime-cutoff",
  "gc-cache-capacity",
  "default-verification-readers",
  "default-verification-workers",
] as const;
export type TuningKey = (typeof TUNING_KEYS)[number];

/**
 * The Tuning editor's change: each field in place, one at its default left
 * out, and `tuning` deleted once nothing is left, as PBS's editor deletes it.
 */
export function tuningChange(
  stored: string | undefined,
  fields: Record<TuningKey, string>,
): DatastoreOptionsChange {
  const next = writeKeys(stored, fields);
  if (next === (stored ?? "")) return {};
  return next === "" ? { delete: ["tuning"] } : { tuning: next };
}

/**
 * The keys of PBS's Notification Thresholds editor (NotificationThresholds.js):
 * the S3 request counts, then the traffic sizes.
 */
export const THRESHOLD_KEYS = [
  "s3-get",
  "s3-put",
  "s3-post",
  "s3-head",
  "s3-delete",
  "s3-upload",
  "s3-download",
] as const;
export type ThresholdKey = (typeof THRESHOLD_KEYS)[number];

/**
 * The thresholds editor's change: each field in place, an empty one left out,
 * and `notification-thresholds` deleted once nothing is left, as PBS's editor
 * deletes it.
 */
export function thresholdsChange(
  stored: string | undefined,
  fields: Record<ThresholdKey, string>,
): DatastoreOptionsChange {
  const next = writeKeys(stored, fields);
  if (next === (stored ?? "")) return {};
  return next === ""
    ? { delete: ["notification-thresholds"] }
    : { "notification-thresholds": next };
}

/** A datastore's maintenance mode: PBS's type and its message. */
export interface Maintenance {
  type: string;
  message: string;
}

// Split at the commas outside quotes, as proxmox-schema's parser does: a
// quoted message may hold commas, at which lib/property-string.ts (made for
// Proxmox VE's unquoted strings) would split it.
function splitOutsideQuotes(raw: string): string[] {
  const out: string[] = [];
  let current = "";
  let quoted = false;
  let escaped = false;
  for (const ch of raw) {
    if (escaped) {
      escaped = false;
    } else if (quoted && ch === "\\") {
      escaped = true;
    } else if (ch === '"') {
      quoted = !quoted;
    } else if (ch === "," && !quoted) {
      out.push(current);
      current = "";
      continue;
    }
    current += ch;
  }
  out.push(current);
  return out;
}

/**
 * maintenance-mode as PBS reads it: `type` is the default key, and a quoted
 * message takes \" for a quote and \\ for a backslash. Null when unset.
 */
export function parseMaintenance(mode: string | undefined): Maintenance | null {
  if (mode === undefined || mode === "") return null;
  const found: Maintenance = { type: "", message: "" };
  for (const seg of splitOutsideQuotes(mode).map(segment)) {
    if (seg.key === "message") {
      const quoted = /^"(.*)"$/s.exec(seg.value);
      found.message =
        quoted === null
          ? seg.value
          : (quoted[1] ?? "").replace(/\\(.)/gs, "$1");
    } else if (isDefaultKeySegment(seg, "type")) {
      found.type = seg.value;
    }
  }
  return found;
}

/**
 * maintenance-mode as PBS's editor writes it (MaintenanceOptions.js): the
 * type, and the message quoted, its backslashes dropped and quotes escaped.
 */
export function printMaintenance(type: string, message: string): string {
  if (message === "") return `type=${type}`;
  const text = message.replaceAll("\\", "").replaceAll('"', '\\"');
  return `type=${type},message="${text}"`;
}

/**
 * The Maintenance editor's change; type "" is None, a delete. A type and
 * message that read as the stored ones change nothing, however PBS quoted them.
 */
export function maintenanceChange(
  stored: string | undefined,
  type: string,
  message: string,
): DatastoreOptionsChange {
  const before = parseMaintenance(stored);
  if (type === "") {
    return before === null ? {} : { delete: ["maintenance-mode"] };
  }
  if (before?.type === type && before.message === message) return {};
  return { "maintenance-mode": printMaintenance(type, message) };
}

/**
 * How PBS's GUI names a maintenance type (Utils.js renderMaintenance); delete,
 * which PBS sets while it removes a datastore, it leaves unnamed.
 */
const MAINTENANCE_LABEL: Record<string, string> = {
  "read-only": "Read only",
  offline: "Offline",
  unmount: "Unmounting",
  "s3-refresh": "S3 refresh",
  delete: "Being removed",
};

/** The maintenance mode in words, "Read only: <message>"; null for none. */
export function maintenanceLabel(mode: string | undefined): string | null {
  const found = parseMaintenance(mode);
  if (found === null) return null;
  const label = MAINTENANCE_LABEL[found.type] ?? found.type;
  return found.message === "" ? label : `${label}: ${found.message}`;
}

/**
 * The tasks a maintenance mode is waiting on (Utils.js renderMaintenance):
 * writes, and for offline and unmount reads too.
 */
export function conflictingTasks(
  mode: string | undefined,
  ops: { read: number; write: number },
): number {
  const type = parseMaintenance(mode)?.type;
  return ops.write + (type === "offline" || type === "unmount" ? ops.read : 0);
}

/** A backend property string's type ("s3"), its default key; "" when it names none. */
export function backendType(backend: string | undefined): string {
  let type = "";
  for (const seg of splitSegments(backend ?? "")) {
    if (isDefaultKeySegment(seg, "type")) type = seg.value;
  }
  return type;
}

/**
 * An S3 datastore's backend in words, "" for one on a filesystem: `type` is
 * the default key, as PBS's GUI reads it (OptionView.js removeDatastore).
 */
export function backendLabel(backend: string | undefined): string {
  const type = backendType(backend);
  if (type === "" || type === "filesystem") return "";
  const { bucket, client } = readKeys(backend, ["bucket", "client"]);
  return type === "s3" ? `S3, bucket ${bucket} on ${client}` : type;
}

/** Whether a change sets or clears anything at all. */
export function isEmptyChange(change: DatastoreOptionsChange): boolean {
  return Object.keys(change).length === 0;
}
