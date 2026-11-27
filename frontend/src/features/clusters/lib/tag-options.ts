// Datacenter Options → Tags, in the shapes Proxmox reads and writes
// (pve-cluster DataCenterConfig.pm, dc/UserTagAccessEdit.js, dc/RegisteredTagsEdit.js).

import { parsePropString, serializePropString } from "./prop-string";

export const USER_TAG_MODES = ["free", "existing", "list", "none"] as const;

export interface TagsForm {
  registeredTags: string;
  /** "" is Proxmox's default (free); otherwise one of USER_TAG_MODES. */
  mode: string;
  /** Semicolon-separated; only sent for the list and existing modes. */
  allowList: string;
  /** tag-style; compared only when both sides have it. */
  tagStyle?: TagStyleForm;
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
  tag_style?: string;
  delete?: string;
} {
  const out: {
    registered_tags?: string;
    user_tag_access?: string;
    tag_style?: string;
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
  if (cur.tagStyle !== undefined && orig.tagStyle !== undefined) {
    const style = buildTagStyle(cur.tagStyle);
    if (style !== buildTagStyle(orig.tagStyle)) {
      if (style === "") del.push("tag-style");
      else out.tag_style = style;
    }
  }
  if (del.length > 0) out.delete = del.join(",");
  return out;
}

/**
 * tag-style as its editor holds it (dc/OptionView.js, form/TagColorGrid.js).
 * "" for shape or ordering is Proxmox's default (circle, alphabetical). A key
 * the editor does not have is kept in `others` and written back as it was.
 */
export interface TagStyleForm {
  shape: string;
  ordering: string;
  caseSensitive: boolean;
  colors: TagColorOverride[];
  others: Record<string, string>;
}

/** One colour override: a tag, its background and, optionally, its text colour, each RRGGBB. */
export interface TagColorOverride {
  tag: string;
  background: string;
  text: string;
}

/** The shapes and orderings with Proxmox's labels (UIOptions.js tagTreeStyles, tagOrderOptions). */
export const TAG_SHAPE_DEFAULT_LABEL = "Default (Circle)";
export const TAG_SHAPES = [
  ["full", "Full"],
  ["circle", "Circle"],
  ["dense", "Dense"],
  ["none", "None"],
] as const;
export const TAG_ORDERING_DEFAULT_LABEL = "Default (Alphabetical)";
export const TAG_ORDERINGS = [
  ["config", "Configuration"],
  ["alphabetical", "Alphabetical"],
] as const;

const TAG_STYLE_KEYS = ["shape", "color-map", "ordering", "case-sensitive"];

/** Reads tag-style as PVE returns it: an object (case-sensitive as 1/0), a property string on some paths. */
export function parseTagStyle(v: unknown): TagStyleForm {
  const raw: Record<string, unknown> =
    typeof v === "string"
      ? parsePropString(v)
      : v && typeof v === "object" && !Array.isArray(v)
        ? (v as Record<string, unknown>)
        : {};
  const text = (key: string): string => {
    const value = raw[key];
    return typeof value === "string" || typeof value === "number"
      ? String(value)
      : "";
  };
  const others: Record<string, string> = {};
  for (const key of Object.keys(raw)) {
    if (!TAG_STYLE_KEYS.includes(key) && text(key) !== "") {
      others[key] = text(key);
    }
  }
  return {
    shape: text("shape"),
    ordering: text("ordering"),
    caseSensitive: text("case-sensitive") === "1",
    colors: text("color-map")
      .split(";")
      .filter(Boolean)
      .map((entry) => {
        const [tag = "", background = "", fg = ""] = entry.split(":");
        return { tag, background, text: fg };
      }),
    others,
  };
}

/** tag-style as a property string, "" when nothing is set (to delete), as Proxmox's editor builds it. */
export function buildTagStyle(form: TagStyleForm): string {
  const colorMap = form.colors
    .filter((c) => c.tag.trim() !== "")
    .map((c) => {
      const pair = `${c.tag.trim()}:${c.background.trim()}`;
      return c.text.trim() === "" ? pair : `${pair}:${c.text.trim()}`;
    })
    .join(";");
  return serializePropString({
    shape: form.shape,
    "color-map": colorMap,
    ordering: form.ordering,
    "case-sensitive": form.caseSensitive ? "1" : "",
    ...form.others,
  });
}

const HEX_COLOR = /^[0-9a-f]{6}$/i;

/** What Proxmox's colour grid refuses, in its words, or null. A row left wholly empty is ignored. */
export function tagStyleProblem(form: TagStyleForm): string | null {
  const rows = form.colors.filter(
    (c) =>
      c.tag.trim() !== "" || c.background.trim() !== "" || c.text.trim() !== "",
  );
  if (rows.some((c) => c.tag.trim() === "")) return "Tag must not be empty.";
  if (
    rows.some(
      (c) =>
        !HEX_COLOR.test(c.background.trim()) ||
        (c.text.trim() !== "" && !HEX_COLOR.test(c.text.trim())),
    )
  ) {
    return "Not a valid color.";
  }
  return null;
}
