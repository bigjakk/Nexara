import type { ElementContent, Root, RootContent } from "hast";
import type { DocsChapter, DocsData } from "./model";

// What the Documentation page does with the docs the build parsed
// (lib/model.ts): no markdown is read here.

export const REPOSITORY_URL = "https://github.com/bigjakk/Nexara";

/** The git ref of the docs this build shipped: its release tag, else master. */
export function githubRef(version: string | undefined): string {
  return version !== undefined && /^v?\d+\.\d+\.\d+$/.test(version)
    ? `v${version.replace(/^v/, "")}`
    : "master";
}

export type LinkTarget = { to: string } | { href: string } | null;

const SAFE_SCHEMES: ReadonlySet<string> = new Set(["http", "https", "mailto"]);

/**
 * Opens a link as the build resolved it (model.ts resolveDocLink): "/docs/…"
 * in the app, an http(s) or mailto URL as it is, any other path as that file
 * of the repository on GitHub, at the ref of the docs shown. No href, or
 * another scheme: no link. Only "/docs/" is the app's: the router would take
 * "//host" for another site.
 */
export function linkTarget(href: string | undefined, ref: string): LinkTarget {
  if (href === undefined || href === "") return null;
  if (href.startsWith("/docs/")) return { to: href };
  const scheme = /^([a-z][a-z0-9+.-]*):/i.exec(href)?.[1]?.toLowerCase();
  if (scheme !== undefined) return SAFE_SCHEMES.has(scheme) ? { href } : null;
  return {
    href: `${REPOSITORY_URL}/blob/${ref}/${href.replace(/^\/+/, "")}`,
  };
}

/**
 * The chapter to show: the one holding the anchor, so a link still lands after
 * its section moved to another chapter; else the one named; else the first.
 */
export function pickChapter(
  data: Pick<DocsData, "chapters" | "anchors">,
  param: string | undefined,
  anchor: string,
): DocsChapter | undefined {
  const named = data.chapters.find((c) => c.id === param);
  const holds = (c: DocsChapter) => data.anchors[`${c.doc}#${anchor}`] === c.id;
  if (anchor !== "" && (named === undefined || !holds(named))) {
    const holder = data.chapters.find(holds);
    if (holder !== undefined) return holder;
  }
  return named ?? data.chapters[0];
}

export interface SearchEntry {
  chapterId: string;
  slug: string;
  title: string;
  /** Where the heading sits: the chapter, and its section when it is deeper. */
  trail: string;
  body: string;
  titleLower: string;
  bodyLower: string;
  order: number;
}

const BLOCK_TAGS: ReadonlySet<string> = new Set([
  "blockquote",
  "br",
  "h1",
  "h2",
  "h3",
  "h4",
  "h5",
  "h6",
  "li",
  "ol",
  "p",
  "pre",
  "table",
  "td",
  "th",
  "tr",
  "ul",
]);

/** Text for search, a space between blocks and cells, none inside a line. */
function textOf(node: Root | RootContent | ElementContent): string {
  if (node.type === "text") return node.value;
  if (node.type !== "element" && node.type !== "root") return "";
  const inner = node.children.map(textOf).join("");
  return node.type === "element" && BLOCK_TAGS.has(node.tagName)
    ? ` ${inner} `
    : inner;
}

const HEADING_TAG = /^h([1-4])$/;

/**
 * One entry per heading down to `####`, holding the text up to the next one.
 * Built from the trees on the first search, not when the page opens.
 */
export function buildSearchIndex(
  chapters: readonly DocsChapter[],
): SearchEntry[] {
  const index: SearchEntry[] = [];
  for (const chapter of chapters) {
    for (const section of chapter.sections) {
      const entries: {
        slug: string;
        title: string;
        deep: boolean;
        parts: string[];
      }[] = [];
      for (const node of section.tree.children) {
        const depth =
          node.type === "element"
            ? HEADING_TAG.exec(node.tagName)?.[1]
            : undefined;
        const id = node.type === "element" ? node.properties["id"] : undefined;
        if (depth !== undefined && typeof id === "string") {
          entries.push({
            slug: id,
            title: textOf(node).trim(),
            deep: Number(depth) > 2,
            parts: [],
          });
        } else {
          // Not .at(): it is newer than the build's browser floor.
          entries[entries.length - 1]?.parts.push(textOf(node));
        }
      }
      for (const e of entries) {
        const body = e.parts.join(" ").replace(/\s+/g, " ").trim();
        index.push({
          chapterId: chapter.id,
          slug: e.slug,
          title: e.title,
          trail: e.deep ? `${chapter.title} › ${section.title}` : chapter.title,
          body,
          titleLower: e.title.toLowerCase(),
          bodyLower: body.toLowerCase(),
          order: index.length,
        });
      }
    }
  }
  return index;
}

export interface SearchHit {
  entry: SearchEntry;
  snippet: string;
}

function snippetAround(body: string, term: string): string {
  const at = body.toLowerCase().indexOf(term);
  if (at < 0)
    return body.length > 140 ? `${body.slice(0, 140).trimEnd()}…` : body;
  const start = Math.max(0, at - 60);
  const end = Math.min(body.length, at + term.length + 80);
  return `${start > 0 ? "…" : ""}${body.slice(start, end).trim()}${end < body.length ? "…" : ""}`;
}

/**
 * Headings whose title or text holds every word of the query, a title match
 * first: a reader looking for "rolling update" wants that section before every
 * paragraph that mentions one.
 */
export function searchGuide(
  index: readonly SearchEntry[],
  query: string,
  limit = 25,
): SearchHit[] {
  const terms = query
    .toLowerCase()
    .split(/\s+/)
    .filter((t) => t !== "");
  if (terms.length === 0) return [];
  return index
    .filter((e) =>
      terms.every((t) => e.titleLower.includes(t) || e.bodyLower.includes(t)),
    )
    .map((e) => {
      const inTitle = terms.filter((t) => e.titleLower.includes(t)).length;
      const inBody = terms.reduce(
        (n, t) => n + Math.min(e.bodyLower.split(t).length - 1, 5),
        0,
      );
      return { entry: e, score: inTitle * 10 + inBody };
    })
    .sort((a, b) => b.score - a.score || a.entry.order - b.entry.order)
    .slice(0, limit)
    .map(({ entry }) => ({
      entry,
      snippet: snippetAround(
        entry.body,
        terms.find((t) => entry.bodyLower.includes(t)) ?? "",
      ),
    }));
}
