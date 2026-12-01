import GithubSlugger from "github-slugger";
import type { Nodes as HastNodes, Root as HastRoot } from "hast";
import type { Definition, Link, Nodes, Root, RootContent } from "mdast";
import { toString } from "mdast-util-to-string";
import remarkGfm from "remark-gfm";
import remarkParse from "remark-parse";
import remarkRehype from "remark-rehype";
import { unified } from "unified";
import {
  CHAPTERS,
  SKIPPED_SECTIONS,
  type ChapterDef,
  type DocId,
} from "./chapters.ts";

// Build time only: vite-plugin-docs.ts runs buildDocsData over docs/ and hands
// the page the result as `virtual:nexara-docs`. The page imports only types
// from here, so no markdown parser ships to the browser. (The .ts extension:
// Vite loads this with its config, and its native loader will need one.)

export interface DocsSection {
  /** The section's `##` heading: GitHub's anchor for it, and its text. */
  slug: string;
  title: string;
  /** The section as HTML (hast), each heading's anchor as its id. */
  tree: HastRoot;
}

export interface DocsChapter {
  id: string;
  title: string;
  doc: DocId;
  sections: DocsSection[];
}

export interface DocsData {
  chapters: DocsChapter[];
  /** The chapter holding each heading, by `${doc}#${anchor}`. */
  anchors: Record<string, string>;
  /** What the page would not show as written: docs-guard.test.ts fails on any. */
  problems: string[];
}

const DOC_IDS: readonly DocId[] = ["admin-guide", "installation"];

/** Where links resolve, as if the files were served from the repository's root. */
const BASE = "https://repository.invalid";

/** The two files, by their path in the repository. */
const DOC_FILES: Readonly<Record<string, DocId>> = {
  "/docs/admin-guide.md": "admin-guide",
  "/docs/installation.md": "installation",
};

interface Section {
  slug: string;
  title: string;
  nodes: RootContent[];
  /** The anchors of every heading in it, its own first. */
  anchors: string[];
}

interface ParsedDoc {
  sections: Section[];
  /** Every link definition in the file: a reference may sit in another section. */
  definitions: Definition[];
}

function eachNode(node: Nodes, visit: (node: Nodes) => void): void {
  visit(node);
  if ("children" in node)
    for (const child of node.children) eachNode(child, visit);
}

/**
 * Splits a file into its `##` sections and gives every heading the anchor
 * GitHub gives it. GitHub slugs the headings of a file in order with one
 * counter, so a repeated title gets -1, -2: slugging section by section would
 * hand out other anchors than the links that use them.
 */
function parseDoc(source: string): ParsedDoc {
  const tree: Root = unified().use(remarkParse).use(remarkGfm).parse(source);
  const slugger = new GithubSlugger();
  const slugs = new Map<Nodes, string>();
  const definitions: Definition[] = [];
  eachNode(tree, (node) => {
    if (node.type === "definition") definitions.push(node);
    if (node.type !== "heading") return;
    const slug = slugger.slug(toString(node));
    node.data = {
      ...node.data,
      hProperties: { ...node.data?.hProperties, id: slug },
    };
    slugs.set(node, slug);
  });

  const top = tree.children;
  const starts = top.flatMap((node, i) =>
    node.type === "heading" && node.depth === 2 ? [i] : [],
  );
  const sections = starts.map((start, i) => {
    const nodes = top.slice(start, starts[i + 1] ?? top.length);
    // The `---` that closes a section is the file's separator, not content.
    while (nodes.at(-1)?.type === "thematicBreak") nodes.pop();
    const anchors: string[] = [];
    for (const node of nodes) {
      eachNode(node, (n) => {
        const slug = slugs.get(n);
        if (slug !== undefined) anchors.push(slug);
      });
    }
    const head = nodes[0];
    return {
      slug: anchors[0] ?? "",
      title: head === undefined ? "" : toString(head),
      nodes,
      anchors,
    };
  });
  return { sections, definitions };
}

/** What resolveDocLink needs to know: where each anchor and file is shown. */
export interface LinkContext {
  anchors: Readonly<Record<string, string>>;
  chapters: readonly { id: string; doc: DocId }[];
}

const SAFE_PROTOCOLS: ReadonlySet<string> = new Set([
  "http:",
  "https:",
  "mailto:",
]);

function decodeAnchor(raw: string): string {
  try {
    return decodeURIComponent(raw);
  } catch {
    return raw;
  }
}

/**
 * The href a link in a doc gets, in the three forms the page tells apart
 * (guide.ts linkTarget): an anchor in either file becomes
 * "/docs/<chapter>#<anchor>"; another file of the repository becomes its path
 * from the repository root, which the page opens on GitHub; an http(s) or
 * mailto URL stays a URL. Any other scheme loses its link. The URL parser
 * decides what is relative, as a browser would: a pattern over the raw text
 * missed "fo\to:", whose tab the parser drops.
 */
export function resolveDocLink(
  url: string,
  from: DocId,
  context: LinkContext,
): { href: string; problem?: string } {
  let resolved: URL;
  try {
    // GitHub reads a relative link from the file it sits in.
    resolved = new URL(url, `${BASE}/docs/${from}.md`);
  } catch {
    return { href: "", problem: `cannot read the link ${url}` };
  }
  if (resolved.origin !== BASE) {
    return SAFE_PROTOCOLS.has(resolved.protocol)
      ? { href: resolved.href }
      : {
          href: "",
          problem: `a ${resolved.protocol} link is not shown: ${url}`,
        };
  }
  const target = DOC_FILES[resolved.pathname];
  const anchor = decodeAnchor(resolved.hash.slice(1));
  if (target !== undefined) {
    const chapter =
      anchor === ""
        ? context.chapters.find((c) => c.doc === target)?.id
        : context.anchors[`${target}#${anchor}`];
    if (chapter !== undefined) {
      return { href: `/docs/${chapter}${anchor === "" ? "" : `#${anchor}`}` };
    }
  }
  const href = `${resolved.pathname.slice(1)}${resolved.search}${resolved.hash}`;
  return target === undefined
    ? { href }
    : { href, problem: `no heading for the link ${url}` };
}

/** Drops what only the build needs, which is most of the page's download. */
function bare<T extends HastNodes>(node: T): T {
  delete node.position;
  delete node.data;
  if ("children" in node) for (const child of node.children) bare(child);
  return node;
}

/**
 * The Documentation page's chapters (chapters.ts) from the two files, each
 * section a ready-made HTML tree. Raw HTML is dropped, as react-markdown's
 * skipHtml did, so it is reported: GitHub would show what the page loses.
 */
export function buildDocsData(
  sources: Readonly<Record<DocId, string>>,
  defs: readonly ChapterDef[] = CHAPTERS,
): DocsData {
  const docs: Record<DocId, ParsedDoc> = {
    "admin-guide": parseDoc(sources["admin-guide"]),
    installation: parseDoc(sources.installation),
  };
  const problems: string[] = [];
  const claimed = new Map<string, string>();
  const anchors: Record<string, string> = {};

  const picked = defs.map((def) => {
    const all = docs[def.doc].sections;
    const sections =
      def.sections === "all"
        ? all.filter((s) => !SKIPPED_SECTIONS.has(s.slug))
        : def.sections.flatMap((slug) => {
            const found = all.find((s) => s.slug === slug);
            if (found === undefined)
              problems.push(`${def.id}: no section "${slug}" in ${def.doc}`);
            return found === undefined ? [] : [found];
          });
    for (const section of sections) {
      const key = `${def.doc}#${section.slug}`;
      const other = claimed.get(key);
      if (other !== undefined)
        problems.push(`${key} is in ${other} and ${def.id}`);
      claimed.set(key, def.id);
      for (const anchor of section.anchors)
        anchors[`${def.doc}#${anchor}`] = def.id;
    }
    return { def, sections };
  });

  const context: LinkContext = { anchors, chapters: defs };
  const rewrite = (node: Link | Definition, doc: DocId) => {
    const link = resolveDocLink(node.url, doc, context);
    node.url = link.href;
    if (link.problem !== undefined) {
      const line = String(node.position?.start.line ?? "?");
      problems.push(`${doc}.md:${line}: ${link.problem}`);
    }
  };
  for (const doc of DOC_IDS) {
    // Each definition once, wherever it sits: a resolved href would not
    // resolve again.
    for (const definition of docs[doc].definitions) rewrite(definition, doc);
    for (const section of docs[doc].sections) {
      if (
        !SKIPPED_SECTIONS.has(section.slug) &&
        !claimed.has(`${doc}#${section.slug}`)
      ) {
        problems.push(`${doc}#${section.slug} is in no chapter`);
      }
      // Every section, shown or not: the admin guide's own contents list
      // links to every section, so it catches a renamed heading too.
      for (const node of section.nodes) {
        eachNode(node, (n) => {
          const at = `${doc}.md:${String(n.position?.start.line ?? "?")}`;
          if (n.type === "link") {
            rewrite(n, doc);
          } else if (n.type === "html" && !n.value.startsWith("<!--")) {
            problems.push(
              `${at}: raw HTML is not shown: ${n.value.split("\n")[0] ?? ""}`,
            );
          } else if (n.type === "image" || n.type === "imageReference") {
            problems.push(`${at}: images are not shown`);
          } else if (n.type === "footnoteDefinition") {
            problems.push(`${at}: footnotes are not shown`);
          }
        });
      }
    }
  }

  // Each section gets its file's definitions, so a reference link resolves
  // when its definition sits in another section, as it does on GitHub.
  const toHast = unified().use(remarkRehype);
  const chapters = picked.map(({ def, sections }) => ({
    id: def.id,
    title: def.title,
    doc: def.doc,
    sections: sections.map((s) => ({
      slug: s.slug,
      title: s.title,
      tree: bare(
        toHast.runSync({
          type: "root",
          children: [...s.nodes, ...docs[def.doc].definitions],
        }),
      ),
    })),
  }));
  return { chapters, anchors, problems };
}
