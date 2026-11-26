import { settle } from "@/lib/settle";
import type { StorageFieldDef } from "../types/storage";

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
    if (field.fixed) continue;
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
