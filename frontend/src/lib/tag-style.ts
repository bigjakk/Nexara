// How Proxmox draws a guest's tags: the order (pve-manager Utils.js renderTags),
// the colour of a tag and its text (proxmox-widget-toolkit Utils.js stringToRGB,
// getTextContrastClass) and the datacenter's overrides (UIOptions.js
// parseTagOverrides). Pure; the tags themselves are split by splitTags.

import { splitTags } from "./tags";

export type TagRGB = [number, number, number];

/** A tag's background and, when its override names one, its text colour. */
export type TagOverride = { bg: TagRGB; fg?: TagRGB };

/** Proxmox's colour for a tag: a hash of its name, lightened onto white. */
export function stringToRGB(text: string): TagRGB {
  if (text === "") return [0, 0, 0];
  const s = `${text}prox`; // gives short strings more variance
  let hash = 0;
  for (let i = 0; i < s.length; i++) {
    hash = s.charCodeAt(i) + ((hash << 5) - hash);
    hash = hash & hash; // to a 32-bit int
  }
  const alpha = 0.7;
  const bg = 255;
  return [
    (hash & 255) * alpha + bg * (1 - alpha),
    ((hash >> 8) & 255) * alpha + bg * (1 - alpha),
    ((hash >> 16) & 255) * alpha + bg * (1 - alpha),
  ];
}

/** Proxmox's simplified SAPC pick: white text on a dark background, black on a light one. */
export function textContrast(rgb: TagRGB): "light" | "dark" {
  const [r, g, b] = rgb.map((c) => (c / 255) ** 2.4) as TagRGB;
  let bg = r * 0.2126729 + g * 0.7151522 + b * 0.072175;
  bg = bg > 0.022 ? bg : bg + (0.022 - bg) ** 1.414;
  const contrastLight = bg ** 0.65 - 1;
  const contrastDark = bg ** 0.56 - 0.046134502;
  return Math.abs(contrastLight) >= Math.abs(contrastDark) ? "light" : "dark";
}

function hexPair(hex: string, at: number): number {
  return parseInt(hex.slice(at, at + 2), 16);
}

/** The tag-style `color-map`, `tag:bg[:fg];…` with RRGGBB colours. */
export function parseColorMap(colorMap: string): Map<string, TagOverride> {
  const out = new Map<string, TagOverride>();
  for (const entry of colorMap.split(";")) {
    if (entry === "") continue;
    const [tag = "", bgHex = "", fgHex = ""] = entry.split(":");
    const bg: TagRGB = [
      hexPair(bgHex, 0),
      hexPair(bgHex, 2),
      hexPair(bgHex, 4),
    ];
    if (tag === "" || bg.some(Number.isNaN)) continue;
    const override: TagOverride = { bg };
    if (fgHex !== "") {
      const fg: TagRGB = [
        hexPair(fgHex, 0),
        hexPair(fgHex, 2),
        hexPair(fgHex, 4),
      ];
      if (!fg.some(Number.isNaN)) override.fg = fg;
    }
    out.set(tag, override);
  }
  return out;
}

const css = (rgb: TagRGB) => `rgb(${rgb.join(", ")})`;

export interface StyledTag {
  tag: string;
  /** CSS colours as Proxmox sets them on the tag. */
  background: string;
  color: string;
}

export interface TagStyleInput {
  /** "config" keeps the order the guest has; anything else sorts. */
  ordering?: string;
  /** The `color-map` of the datacenter's tag-style. */
  colorMap?: string;
}

/** A guest's tags as Proxmox draws them: ordered, each with its colours. */
export function styleTags(
  tags: string,
  style: TagStyleInput = {},
): StyledTag[] {
  let list = splitTags(tags);
  if (style.ordering !== "config") {
    list = [...list].sort((a, b) => {
      const al = a.toLowerCase();
      const bl = b.toLowerCase();
      return al < bl ? -1 : bl < al ? 1 : a.localeCompare(b);
    });
  }
  const overrides = parseColorMap(style.colorMap ?? "");
  return list.map((tag) => {
    const override = overrides.get(tag);
    const bg = override?.bg ?? stringToRGB(tag);
    const color = override?.fg
      ? css(override.fg)
      : textContrast(bg) === "light"
        ? "#fff"
        : "#000";
    return { tag, background: css(bg), color };
  });
}

/** What Proxmox lets a tag hold while typing (Utils.js tagCharRegex). */
export const TAG_CHAR = /^[a-z0-9+_.-]+$/i;

/** `text` without the characters a tag cannot hold. */
export function keepTagChars(text: string): string {
  // PVE_TAG_RE: the first character is a letter, a digit or _.
  return text.replace(/[^a-z0-9+_.-]/gi, "").replace(/^[-+.]+/, "");
}

/**
 * The tags that differ between `original` and `next` (added or removed) which
 * Proxmox's tag access would refuse a caller without Sys.Modify on /
 * (GuestHelpers.pm assert_tag_permissions): with `user-allow` list, existing or
 * none, any tag outside `allowed`; in free mode (the default) the registered
 * tags, which `allowed` leaves out for such a caller. Unknown options refuse none.
 */
export function tagsOutsideAllowed(
  next: string,
  original: string,
  allowed: readonly string[] | undefined,
  userAllow: string,
  registered: readonly string[] = [],
): string[] {
  if (allowed === undefined) return [];
  const free = userAllow === "" || userAllow === "free";
  const before = splitTags(original);
  const after = splitTags(next);
  const changed = [
    ...after.filter((t) => !before.includes(t)),
    ...before.filter((t) => !after.includes(t)),
  ];
  return changed.filter(
    (t) => !allowed.includes(t) && (!free || registered.includes(t)),
  );
}
