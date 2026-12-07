import {
  STORAGE_CONTENT_OPTIONS,
  STORAGE_VOLUME_TYPE_OPTIONS,
  type StorageContentType,
} from "../types/storage";

/**
 * Proxmox's generic content types: a volume type allows, and is allowed by,
 * the generic type it belongs to (Utils.js genericContentType).
 */
const GENERIC_CONTENT_TYPE: Readonly<Record<string, string>> = {
  "vm-vol": "images",
  "vm-state": "images",
  "ct-vol": "rootdir",
};

/**
 * Whether the content types of a storage, a list or a comma separated string,
 * allow `type`. A generic type allows its volume types and is allowed by any
 * of them (pve-manager www/manager6/Utils.js contentAllows).
 */
export function contentAllows(
  content: readonly string[] | string,
  type: string,
): boolean {
  const list = typeof content === "string" ? content.split(",") : content;
  const generic = GENERIC_CONTENT_TYPE[type];
  return list.some(
    (ct) =>
      ct === type ||
      ct === generic ||
      (GENERIC_CONTENT_TYPE[ct] !== undefined &&
        GENERIC_CONTENT_TYPE[ct] === type),
  );
}

/** Whether any of the content types is a volume type (Proxmox's usesVolumeType). */
export function usesVolumeType(content: Iterable<string>): boolean {
  for (const ct of content) {
    if (GENERIC_CONTENT_TYPE[ct] !== undefined) return true;
  }
  return false;
}

/**
 * The choices of the content selector for the types a storage type takes:
 * with volume types each follows its generic type, and a generic type says what
 * it stands for ("Disk images (all VM)"), as ContentTypeSelector.js lists them.
 */
export function contentChoices(
  available: readonly StorageContentType[],
  withVolumeTypes: boolean,
  excluded: readonly StorageContentType[] = [],
): { value: StorageContentType; label: string }[] {
  const out: { value: StorageContentType; label: string }[] = [];
  for (const ct of STORAGE_CONTENT_OPTIONS) {
    if (!available.includes(ct.value)) continue;
    const volumes = withVolumeTypes
      ? STORAGE_VOLUME_TYPE_OPTIONS.filter(
          (v) => v.generic === ct.value && !excluded.includes(v.value),
        )
      : [];
    const all =
      volumes.length === 0
        ? ""
        : ct.value === "images"
          ? " (all VM)"
          : " (all CT)";
    out.push({ value: ct.value, label: ct.label + all }, ...volumes);
  }
  return out;
}
