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
