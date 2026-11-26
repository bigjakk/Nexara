import { checkInteger } from "@/lib/field-checks";
import { settle } from "@/lib/settle";
import {
  checkRetention,
  keepAllDraft,
  retentionFromString,
  retentionText,
  type RetentionDraft,
  type RetentionErrors,
} from "@/features/backup/lib/retention";
import type { StorageConfigResponse } from "../types/storage";

/*
 * The Backup Retention tab of Proxmox's storage editor (panel/BackupJobPrune.js,
 * storage/Base.js): "Keep all backups" or the six keep counts, and the maximum
 * of protected backups, where -1 is unlimited and blank is Proxmox's default.
 */

/** The types whose content can hold backups, and so have the tab. */
const RETENTION_TYPES = new Set([
  "dir",
  "btrfs",
  "nfs",
  "cifs",
  "cephfs",
  "pbs",
]);

export function hasRetentionTab(storageType: string): boolean {
  return RETENTION_TYPES.has(storageType);
}

export interface StorageRetention {
  retention: RetentionDraft;
  /** Text of the maximum of protected backups; "" is unset. */
  maxProtected: string;
}

export interface StorageRetentionErrors {
  keep?: RetentionErrors;
  maxProtected?: string;
}

/** What Add starts with: keep everything, as Proxmox's Add window does. */
export function newStorageRetention(): StorageRetention {
  return { retention: keepAllDraft(), maxProtected: "" };
}

/** What Edit opens with, from the storage's own settings. */
export function storageRetentionOf(
  cfg: StorageConfigResponse,
): StorageRetention {
  const max = cfg["max-protected-backups"];
  return {
    retention: retentionFromString(cfg["prune-backups"]),
    maxProtected: max === undefined ? "" : String(max),
  };
}

/** Proxmox's bounds: keep counts of 1 or more, and a maximum of -1 or more. */
export function checkStorageRetention(
  value: StorageRetention,
): StorageRetentionErrors | undefined {
  const keep = checkRetention(value.retention);
  const max = checkInteger(value.maxProtected, -1, Infinity);
  if (keep === undefined && max.ok) return undefined;
  return {
    ...(keep !== undefined ? { keep } : {}),
    ...(!max.ok ? { maxProtected: max.error } : {}),
  };
}

function maxProtectedValue(text: string): string | null {
  const checked = checkInteger(text, -1, Infinity);
  return checked.ok && checked.value !== null ? String(checked.value) : null;
}

/** What a new storage sends; a blank retention sends nothing. */
export function storageRetentionCreate(
  value: StorageRetention,
): Record<string, string> {
  const out: Record<string, string> = {};
  const text = retentionText(value.retention);
  if (text !== "") out["prune-backups"] = text;
  const max = maxProtectedValue(value.maxProtected);
  if (max !== null) out["max-protected-backups"] = max;
  return out;
}

/** What Edit sends: only a changed setting, and an emptied one through `delete`. */
export function storageRetentionEdit(
  opened: StorageRetention,
  now: StorageRetention,
): { params: Record<string, string>; delete: string[] } {
  const out = { params: {} as Record<string, string>, delete: [] as string[] };
  const text = (v: StorageRetention) => retentionText(v.retention);
  const prune = settle(
    text(opened) === "" ? null : text(opened),
    text(now) === "" ? null : text(now),
  );
  if (prune.kind === "set") out.params["prune-backups"] = prune.value;
  if (prune.kind === "clear") out.delete.push("prune-backups");
  const max = settle(
    maxProtectedValue(opened.maxProtected),
    maxProtectedValue(now.maxProtected),
  );
  if (max.kind === "set") out.params["max-protected-backups"] = max.value;
  if (max.kind === "clear") out.delete.push("max-protected-backups");
  return out;
}
