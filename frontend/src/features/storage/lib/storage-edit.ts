import { settle } from "@/lib/settle";
import {
  isNodePVEAtLeast,
  isPVEVersionKnown,
  nodePVEVersion,
} from "@/lib/pve-version";
import {
  STORAGE_CONTENT_SINCE,
  STORAGE_TYPE_CONTENT,
  type StorageContentType,
  type StorageFieldDef,
  type StorageType,
} from "../types/storage";

/** What an Edit sends for the type's own fields. */
export interface StorageEditRequest {
  params: Record<string, string>;
  /** Settings to clear, which Proxmox clears only through `delete`. */
  delete: string[];
}

/**
 * The change between the values a storage was opened with and the form now.
 *
 * Only a changed field goes out. A field set at open that is now blank, or a
 * select put back to Default, is cleared through `delete` (an empty value is
 * dropped by the API). Proxmox refuses to clear a required or fixed setting,
 * and a blank password means "keep it", so those are never cleared.
 */
export function storageEditRequest(
  opened: Record<string, string>,
  form: Record<string, string>,
  fields: readonly StorageFieldDef[],
): StorageEditRequest {
  const out: StorageEditRequest = { params: {}, delete: [] };
  for (const field of fields) {
    if (field.fixed || field.fixedOnEdit) continue;
    const was = opened[field.key] ?? "";
    const now = form[field.key] ?? "";
    const outcome = settle(was === "" ? null : was, now === "" ? null : now);
    if (outcome.kind === "set") {
      out.params[field.key] = outcome.value;
    } else if (
      outcome.kind === "clear" &&
      !field.required &&
      field.type !== "password"
    ) {
      out.delete.push(field.key);
    }
  }
  return out;
}

/** Whether a checkbox field is ticked by the value the form holds. */
export function checkboxChecked(
  field: StorageFieldDef,
  value: string | undefined,
): boolean {
  const on = (value ?? "").split(",").includes(field.valueOn ?? "1");
  return field.inverted === true ? !on : on;
}

/** The value a checkbox field writes. A deleteEmpty one writes nothing when unticked. */
export function checkboxValue(
  field: StorageFieldDef,
  checked: boolean,
): string {
  // An inverted checkbox writes the setting while unticked.
  if (field.inverted === true) {
    return checked ? (field.deleteEmpty ? "" : "0") : (field.valueOn ?? "1");
  }
  if (checked) return field.valueOn ?? "1";
  return field.deleteEmpty ? "" : "0";
}

/**
 * A form value by its key: an own property only, so a plugin setting named like
 * an Object.prototype member ("constructor") reads as unset, not as a function.
 */
export function own(
  params: Record<string, string>,
  key: string,
): string | undefined {
  return Object.hasOwn(params, key) ? params[key] : undefined;
}

/** Whether a field shows for the form's values (visibleWhen); one without the rule always does. */
export function fieldShown(
  field: StorageFieldDef,
  params: Record<string, string>,
): boolean {
  const rule = field.visibleWhen;
  return rule === undefined || rule.in.includes(params[rule.key] ?? "");
}

/** What Add starts a type's fields with. */
export function fieldDefaults(
  fields: readonly StorageFieldDef[],
): Record<string, string> {
  return Object.fromEntries(
    fields.flatMap((f) =>
      f.defaultValue === undefined ? [] : [[f.key, f.defaultValue]],
    ),
  );
}

/**
 * How many of the cluster's nodes know a setting that first appeared in
 * `since`: "all" (none is known to be older, or no version is known yet),
 * "some" (an older node drops the key when it rewrites storage.cfg), or
 * "none" (every node is known to be older).
 */
export function nodeSupport(
  nodes: readonly { pve_version: string }[] | undefined,
  since: string | undefined,
): "all" | "some" | "none" {
  if (since === undefined || nodes === undefined) return "all";
  const older = nodes.filter(
    (n) =>
      isPVEVersionKnown(nodePVEVersion(n.pve_version)) &&
      !isNodePVEAtLeast(n.pve_version, since),
  ).length;
  if (older === 0) return "all";
  return older === nodes.length ? "none" : "some";
}

/**
 * The fields a dialog offers: one a version rule hides only when every node is
 * known to be older and the storage does not already use it.
 */
export function offeredFields(
  fields: readonly StorageFieldDef[],
  nodes: readonly { pve_version: string }[] | undefined,
  stored: Record<string, string>,
): StorageFieldDef[] {
  return fields.filter(
    (f) =>
      nodeSupport(nodes, f.since) !== "none" || (stored[f.key] ?? "") !== "",
  );
}

/**
 * The content types a dialog offers for a storage type: one no node is known
 * to take is left out, unless the storage already holds it.
 */
export function offeredContent(
  type: StorageType,
  nodes: readonly { pve_version: string }[] | undefined,
  stored: ReadonlySet<StorageContentType>,
): StorageContentType[] {
  return STORAGE_TYPE_CONTENT[type].filter(
    (ct) =>
      nodeSupport(nodes, STORAGE_CONTENT_SINCE[ct]) !== "none" ||
      stored.has(ct),
  );
}

/** The offered content types some node is known to drop, for the dialog's warning. */
export function contentSomeNodesDrop(
  offered: readonly StorageContentType[],
  nodes: readonly { pve_version: string }[] | undefined,
): StorageContentType[] {
  return offered.filter(
    (ct) => nodeSupport(nodes, STORAGE_CONTENT_SINCE[ct]) === "some",
  );
}
