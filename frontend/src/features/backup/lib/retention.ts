import { checkInteger } from "@/features/clusters/lib/node-options";
import {
  parsePropString,
  serializePropString,
} from "@/features/clusters/lib/prop-string";
import { RETENTION_KEYS } from "./prune-summary";

/*
 * Backup retention as Proxmox's editors hold it (panel/BackupJobPrune.js): "Keep all
 * backups", or the six keep counts, each at least 1. A job keeps it as an object,
 * a storage as the property string `keep-last=3,keep-weekly=2`.
 */

export type RetentionKey = (typeof RETENTION_KEYS)[number][0];

export interface RetentionDraft {
  keepAll: boolean;
  keep: Record<RetentionKey, string>;
}

export type RetentionErrors = Partial<Record<RetentionKey, string>>;

/** A draft from stored keys. A keep count of 0 keeps nothing and opens blank. */
export function retentionFromProps(
  props: Record<string, string>,
): RetentionDraft {
  const keep = {} as Record<RetentionKey, string>;
  for (const [key] of RETENTION_KEYS) {
    const count = props[key] ?? "";
    keep[key] = count === "0" ? "" : count;
  }
  return { keepAll: props["keep-all"] === "1", keep };
}

/** A draft from a storage's prune-backups string. */
export function retentionFromString(text: string | undefined): RetentionDraft {
  return retentionFromProps(parsePropString(text));
}

/** The bounds Proxmox's editor holds the keep counts to; undefined when there is nothing to say. */
export function checkRetention(
  draft: RetentionDraft,
): RetentionErrors | undefined {
  if (draft.keepAll) return undefined;
  const errors: RetentionErrors = {};
  for (const [key] of RETENTION_KEYS) {
    const checked = checkInteger(draft.keep[key], 1, Infinity);
    if (!checked.ok) errors[key] = checked.error;
  }
  return Object.keys(errors).length > 0 ? errors : undefined;
}

function integerText(text: string): string {
  const checked = checkInteger(text, 1, Infinity);
  return checked.ok && checked.value !== null ? String(checked.value) : "";
}

/**
 * The draft printed the one way, so equal settings print equal strings; an empty
 * count is left out, and "" means no retention of its own.
 */
export function retentionText(draft: RetentionDraft): string {
  if (draft.keepAll) return serializePropString({ "keep-all": "1" });
  return serializePropString(
    Object.fromEntries(
      RETENTION_KEYS.map(([key]) => [key, integerText(draft.keep[key])]),
    ),
  );
}

/** A new draft that keeps everything, as Proxmox's Add storage window starts. */
export function keepAllDraft(): RetentionDraft {
  return {
    keepAll: true,
    keep: Object.fromEntries(
      RETENTION_KEYS.map(([key]) => [key, ""]),
    ) as Record<RetentionKey, string>,
  };
}
