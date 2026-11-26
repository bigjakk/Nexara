import { joinSegments, setSegment, splitSegments } from "@/lib/property-string";
import type {
  DatastoreOptionKey,
  DatastoreOptionsUpdate,
  NotificationMode,
  PBSDatastoreConfig,
} from "../types/pbs-datastore";
import { PBS_FEATURES, pbsOffers } from "./pbs-version";

// What the Configuration card's editors send: only the options the operator
// changed, under PBS's own names, as PBS's own editors do (www/datastore/
// OptionView.js and Notes.js, www/window/GCJobEdit.js and NotifyOptions.js),
// with a property string edited in place: the keys no field shows are kept.

/** What one editor changes: the options it sets, and those it clears. */
export type DatastoreOptionsChange = Omit<DatastoreOptionsUpdate, "digest">;

/**
 * A text option's change: the trimmed text when it moved (PBS trims a comment
 * itself), delete when it was emptied, nothing when it stayed.
 */
export function textOptionChange(
  key: "comment" | "gc-schedule",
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
  key: "verify-new",
  stored: boolean | undefined,
  on: boolean,
): DatastoreOptionsChange {
  if (on === (stored ?? false)) return {};
  const change: DatastoreOptionsChange = {};
  if (on) change[key] = true;
  else change.delete = [key];
  return change;
}

/** The kinds of job a datastore's `notify` names, in PBS's editor's order. */
export const NOTIFY_KINDS = ["verify", "sync", "prune", "gc"] as const;
export type NotifyKind = (typeof NOTIFY_KINDS)[number];

/** When legacy-sendmail mails about a kind of job; "" is PBS's default. */
export type NotifyWhen = "" | "always" | "error" | "never";

export type NotifyChoices = Record<NotifyKind, string>;

function isNotifyKind(key: string | null): key is NotifyKind {
  return (NOTIFY_KINDS as readonly (string | null)[]).includes(key);
}

/** Each kind's setting in a `notify` string; "" for a kind it leaves out. */
export function parseNotify(notify: string | undefined): NotifyChoices {
  const out: NotifyChoices = { verify: "", sync: "", prune: "", gc: "" };
  for (const seg of splitSegments(notify ?? "")) {
    if (isNotifyKind(seg.key)) out[seg.key] = seg.value;
  }
  return out;
}

/**
 * `notify` with each kind set as chosen, a kind at its default left out, and
 * every segment no kind owns kept in its place; "" when nothing is left.
 */
export function printNotify(
  stored: string | undefined,
  choices: NotifyChoices,
): string {
  const before = parseNotify(stored);
  let segs = splitSegments(stored ?? "");
  for (const kind of NOTIFY_KINDS) {
    const when = choices[kind];
    if (when === before[kind]) continue;
    segs = setSegment(
      segs,
      (s) => s.key === kind,
      when === "" ? null : `${kind}=${when}`,
    );
  }
  return joinSegments(segs);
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

/** Whether a change sets or clears anything at all. */
export function isEmptyChange(change: DatastoreOptionsChange): boolean {
  return Object.keys(change).length === 0;
}
