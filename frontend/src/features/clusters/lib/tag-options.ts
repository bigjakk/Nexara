// Datacenter Options → Tags, in the shapes Proxmox reads and writes
// (pve-cluster DataCenterConfig.pm, dc/UserTagAccessEdit.js, dc/RegisteredTagsEdit.js).

export const USER_TAG_MODES = ["free", "existing", "list", "none"] as const;

export interface TagsForm {
  registeredTags: string;
  /** "" is Proxmox's default (free); otherwise one of USER_TAG_MODES. */
  mode: string;
  /** Semicolon-separated; only sent for the list and existing modes. */
  allowList: string;
}

function listText(v: unknown): string {
  if (Array.isArray(v)) return v.map(String).join(";");
  return typeof v === "string" ? v : "";
}

/** Reads user-tag-access as PVE returns it: an object, a property string on some paths. */
export function parseUserTagAccess(v: unknown): {
  mode: string;
  allowList: string;
} {
  let obj: Record<string, unknown> = {};
  if (v && typeof v === "object" && !Array.isArray(v)) {
    obj = v as Record<string, unknown>;
  } else if (typeof v === "string") {
    for (const part of v.split(",")) {
      const [k, ...rest] = part.split("=");
      if (k) obj[k.trim()] = rest.join("=");
    }
  }
  const mode = typeof obj["user-allow"] === "string" ? obj["user-allow"] : "";
  return { mode, allowList: listText(obj["user-allow-list"]) };
}

/**
 * user-tag-access as a property string, "" when nothing is set. As Proxmox's editor, a stored
 * list is kept when the mode moves off list/existing, and the default mode sends no user-allow.
 */
export function buildUserTagAccess(mode: string, allowList: string): string {
  const list = allowList
    .split(/[;,\s]+/)
    .filter(Boolean)
    .join(";");
  return [
    mode !== "" ? `user-allow=${mode}` : "",
    list !== "" ? `user-allow-list=${list}` : "",
  ]
    .filter(Boolean)
    .join(",");
}

/** The PUT /tags body for what changed: a value is set, an emptied one goes in delete. */
export function changedTagsParams(
  cur: TagsForm,
  orig: TagsForm,
): {
  registered_tags?: string;
  user_tag_access?: string;
  delete?: string;
} {
  const out: {
    registered_tags?: string;
    user_tag_access?: string;
    delete?: string;
  } = {};
  const del: string[] = [];
  if (cur.registeredTags !== orig.registeredTags) {
    if (cur.registeredTags === "") del.push("registered-tags");
    else out.registered_tags = cur.registeredTags;
  }
  const next = buildUserTagAccess(cur.mode, cur.allowList);
  if (next !== buildUserTagAccess(orig.mode, orig.allowList)) {
    if (next === "") del.push("user-tag-access");
    else out.user_tag_access = next;
  }
  if (del.length > 0) out.delete = del.join(",");
  return out;
}
