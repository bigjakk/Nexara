import { checkInteger } from "@/lib/field-checks";
import { RETENTION_KEYS } from "./prune-summary";
import type { RetentionDraft } from "./retention";

/** Where a datastore keeps its data, as PBS's Add Datastore has it. */
export type DatastoreType = "local" | "removable" | "s3";

/** What Add Datastore sends (POST …/datastores), under PBS's own names. */
export interface DatastoreCreateRequest {
  name: string;
  path: string;
  "backing-device"?: string;
  backend?: string;
  comment?: string;
  "gc-schedule"?: string;
  "prune-schedule"?: string;
  "keep-last"?: number;
  "keep-hourly"?: number;
  "keep-daily"?: number;
  "keep-weekly"?: number;
  "keep-monthly"?: number;
  "keep-yearly"?: number;
  "reuse-datastore"?: boolean;
  "overwrite-in-use"?: boolean;
  "notification-mode"?: "notification-system";
}

export interface DatastoreCreateForm {
  type: DatastoreType;
  name: string;
  path: string;
  /** A removable datastore's partition UUID. */
  device: string;
  /** An S3 datastore's endpoint id and bucket. */
  s3Client: string;
  bucket: string;
  comment: string;
  /** "" is none; PBS's editor starts both on "daily". */
  gcSchedule: string;
  pruneSchedule: string;
  retention: RetentionDraft;
  reuse: boolean;
  overwriteInUse: boolean;
}

/** What the server's version has of the fields Add Datastore sends. */
export interface DatastoreCreateOffers {
  /** notification-mode: new datastores use the notification system. */
  notificationMode: boolean;
}

/** DATASTORE_SCHEMA: 3 to 32 characters of a PBS safe id. */
export function validDatastoreName(name: string): boolean {
  return (
    /^[A-Za-z0-9_][A-Za-z0-9._-]*$/.test(name) &&
    name.length >= 3 &&
    name.length <= 32
  );
}

/**
 * System directories a datastore cannot sit in or under: PBS's create chowns an
 * existing directory with its root worker. Nexara's server refuses the same.
 */
const FORBIDDEN_ROOTS = [
  "/etc",
  "/usr",
  "/bin",
  "/sbin",
  "/lib",
  "/lib64",
  "/root",
  "/boot",
  "/proc",
  "/sys",
  "/dev",
  "/run",
  "/var/lib/proxmox-backup",
  "/var",
  "/home",
] as const;

/** posix path.Clean, enough to tell a clean path from one that is not. */
function cleanPath(p: string): string {
  const out: string[] = [];
  for (const seg of p.split("/")) {
    if (seg === "" || seg === ".") continue;
    if (seg === "..") out.pop();
    else out.push(seg);
  }
  return (p.startsWith("/") ? "/" : "") + out.join("/");
}

export type PathProblem =
  | "required"
  | "root"
  | "absolute"
  | "relative"
  | "unclean"
  | "system"
  | "topLevel"
  | "";

/**
 * What the path may not be (the server checks the same, and PBS only "/"): empty,
 * not clean (a "." or ".." segment, a doubled or trailing slash), "/", a system
 * directory or below one, a top-level directory for an S3 cache (PBS skips its
 * emptiness check there), and, for a removable datastore, an absolute one (it is
 * relative to the device) — for the others a relative one. "" when it is fine.
 */
export function pathProblem(type: DatastoreType, path: string): PathProblem {
  const p = path.trim();
  if (p === "") return "required";
  if (type === "removable") {
    if (p.startsWith("/")) return "absolute";
    return cleanPath(p) === p && p !== "." ? "" : "unclean";
  }
  if (!p.startsWith("/")) return "relative";
  if (p === "/") return "root";
  if (cleanPath(p) !== p || p.endsWith("/")) return "unclean";
  if (FORBIDDEN_ROOTS.some((r) => p === r || p.startsWith(`${r}/`))) {
    return "system";
  }
  if (type === "s3" && p.split("/").length === 2) return "topLevel";
  return "";
}

/** Whether the form can be sent: PBS's own required fields and its name rule. */
export function datastoreFormReady(f: DatastoreCreateForm): boolean {
  if (!validDatastoreName(f.name) || pathProblem(f.type, f.path) !== "") {
    return false;
  }
  if (f.type === "removable" && f.device === "") return false;
  if (f.type === "s3" && (f.s3Client === "" || f.bucket.trim() === "")) {
    return false;
  }
  return RETENTION_KEYS.every(
    ([key]) => checkInteger(f.retention.keep[key], 1, Infinity).ok,
  );
}

/** The request the form stands for: only what is set is named. */
export function buildDatastoreCreate(
  f: DatastoreCreateForm,
  offers: DatastoreCreateOffers,
): DatastoreCreateRequest {
  const out: DatastoreCreateRequest = { name: f.name, path: f.path.trim() };
  if (f.type === "removable") out["backing-device"] = f.device;
  if (f.type === "s3") {
    out.backend = `type=s3,client=${f.s3Client},bucket=${f.bucket.trim()}`;
  }
  if (f.comment.trim() !== "") out.comment = f.comment.trim();
  if (f.gcSchedule !== "") out["gc-schedule"] = f.gcSchedule;
  if (f.pruneSchedule !== "") out["prune-schedule"] = f.pruneSchedule;
  for (const [key] of RETENTION_KEYS) {
    const checked = checkInteger(f.retention.keep[key], 1, Infinity);
    if (checked.ok && checked.value !== null) out[key] = checked.value;
  }
  if (f.reuse) {
    out["reuse-datastore"] = true;
    if (f.type === "s3" && f.overwriteInUse) out["overwrite-in-use"] = true;
  }
  if (offers.notificationMode) out["notification-mode"] = "notification-system";
  return out;
}
