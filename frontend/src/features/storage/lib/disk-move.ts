import {
  DISK_IMAGE_FORMATS,
  type NodeStorage,
  storageSupportsFormatChoice,
} from "@/features/storage/types/storage";

/**
 * Parse the bandwidth-limit field. Blank means "storage default" (0); anything
 * that isn't a whole non-negative number is rejected rather than silently
 * coerced, since a bad value here would throttle a multi-hour copy.
 */
export function parseBwlimit(text: string): {
  value: number;
  invalid: boolean;
} {
  if (text === "") return { value: 0, invalid: false };
  const n = Number(text);
  return {
    value: n,
    invalid: !Number.isInteger(n) || n < 0,
  };
}

/**
 * The formats a disk moved onto the target may take: the store's own, as its
 * node reports them (Proxmox's DiskStorageSelector, which never offers
 * subvol), or, without them, what its type allows. One or none is no choice.
 */
export function diskFormatChoices(
  targetStorageType: string | undefined,
  targetFormats?: NodeStorage["formats"],
): string[] {
  if (targetFormats)
    return targetFormats.supported.filter((f) => f !== "subvol");
  return storageSupportsFormatChoice(targetStorageType)
    ? DISK_IMAGE_FORMATS.map((f) => f.value)
    : [];
}

/**
 * Resolve which format a move should request. A target that takes one format
 * only (raw on block-backed storage) is sent nothing. Otherwise an untouched
 * field (null) falls back to the source format when the target takes it —
 * sending nothing would let Proxmox allocate in the target storage's default
 * format and silently convert the image.
 */
export function resolveDiskFormat(
  chosen: string | null,
  sourceFormat: string | undefined,
  targetStorageType: string | undefined,
  targetFormats?: NodeStorage["formats"],
): string {
  const choices = diskFormatChoices(targetStorageType, targetFormats);
  if (choices.length <= 1) return "";
  // A choice the target does not take (picked for another store) is dropped.
  if (chosen !== null && (chosen === "" || choices.includes(chosen))) {
    return chosen;
  }
  return choices.includes(sourceFormat ?? "") ? (sourceFormat ?? "") : "";
}
