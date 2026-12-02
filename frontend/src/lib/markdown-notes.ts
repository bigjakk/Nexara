import GithubSlugger from "github-slugger";
import type { Element, ElementContent, Root } from "hast";
import type { Html, Root as MdastRoot, Table, Text } from "mdast";
import remarkGfm from "remark-gfm";
import remarkParse from "remark-parse";
import remarkRehype from "remark-rehype";
import { unified } from "unified";

// Notes as Proxmox shows them (proxmox-widget-toolkit Markdown/Parser.js), as a
// hast tree that is safe to render: it holds no script, no event handler, no
// style, no javascript: link and no remote image. Raw HTML never reaches the
// tree as markup (it is shown as its own source), so the tree is built only from
// the elements Markdown itself makes and every URL in it is checked below.

/** Schemes Proxmox refuses on a link (Parser.js `_denyRE`). */
const DENIED_SCHEMES = new Set([
  "javascript",
  "vbscript",
  "livescript",
  "mocha",
  "data",
  "jar",
]);

/** The one `data:` URL kept: a raster image (Parser.js `_imgDataMimeRE`). */
const RASTER_DATA_IMAGE =
  /^data:image\/(?:png|gif|jpeg|jpg|webp|x-icon|vnd\.microsoft\.icon|bmp)[;,]/i;

const COMMENT_ONLY = /^\s*(?:<!--[\s\S]*?-->\s*)+$/;

/** Properties that never survive, whatever made them. */
function isDangerousProperty(name: string): boolean {
  return name === "style" || name.startsWith("on") || name === "srcSet";
}

type UrlKind =
  | { kind: "fragment"; fragment: string }
  | { kind: "http"; url: string }
  | { kind: "other"; url: string }
  | { kind: "data"; url: string }
  | { kind: "none" };

/**
 * What a URL is. Browsers drop tabs, newlines and other control characters
 * inside a scheme, so `java\tscript:` is `javascript:`: classify the same way.
 * A relative or protocol-relative URL is "none": it would resolve against
 * Nexara, not Proxmox, so it is never a link.
 */
function classify(raw: string): UrlKind {
  // eslint-disable-next-line no-control-regex
  const url = raw.replace(/[\u0000- \u007f-\u009f]/g, "");
  if (url.startsWith("#")) return { kind: "fragment", fragment: url.slice(1) };
  const m = /^([a-z][a-z0-9+.-]*):/i.exec(url);
  if (m?.[1] === undefined) return { kind: "none" };
  const scheme = m[1].toLowerCase();
  if (scheme === "data") return { kind: "data", url: raw.trim() };
  if (DENIED_SCHEMES.has(scheme)) return { kind: "none" };
  if (scheme === "http" || scheme === "https") return { kind: "http", url };
  return { kind: "other", url };
}

/** Cells a table may be padded to before its columns stop being padded. */
const MAX_PADDED_CELLS = 20_000;

/**
 * mdast-util-to-hast pads every row to the header's column count, so a few
 * hundred bytes of header and a long column of one-cell rows become millions of
 * elements and freeze the page for everyone who views the note. Without `align`
 * it emits only the cells written.
 */
function limitTablePadding(table: Table): void {
  const columns = table.align?.length ?? 0;
  if (columns * table.children.length > MAX_PADDED_CELLS) delete table.align;
}

/**
 * Raw HTML shows as the text of its source; a comment shows as nothing, as in
 * Proxmox. The tree then holds no `html` node, so nothing can become markup.
 */
function rawHtmlAsText() {
  return (tree: MdastRoot): void => {
    const walk = (parent: { children: unknown[] }): void => {
      parent.children = parent.children.flatMap((child) => {
        const node = child as { type: string; value?: string };
        if (node.type === "html") {
          const html = child as Html;
          if (COMMENT_ONLY.test(html.value)) return [];
          const text: Text = { type: "text", value: html.value };
          return [text];
        }
        if (node.type === "table") limitTablePadding(child as Table);
        if ("children" in node) walk(node as { children: unknown[] });
        return [child];
      });
    };
    walk(tree);
  };
}

function textOf(nodes: ElementContent[]): string {
  return nodes
    .map((n) =>
      n.type === "text"
        ? n.value
        : n.type === "element"
          ? textOf(n.children)
          : "",
    )
    .join("");
}

function sanitizeChildren(
  children: ElementContent[],
  ctx: Context,
): ElementContent[] {
  return children.flatMap((child) => sanitizeNode(child, ctx));
}

interface Context {
  prefix: string;
  slugger: GithubSlugger;
}

const HEADING = /^h[1-6]$/;

function stringProp(el: Element, name: string): string | undefined {
  const v = el.properties[name];
  return typeof v === "string" ? v : undefined;
}

function sanitizeNode(node: ElementContent, ctx: Context): ElementContent[] {
  if (node.type === "comment") return [];
  if (node.type !== "element") return [node];

  const children = sanitizeChildren(node.children, ctx);
  const properties: Element["properties"] = {};
  for (const [name, value] of Object.entries(node.properties)) {
    if (!isDangerousProperty(name)) properties[name] = value;
  }
  const el: Element = { ...node, properties, children };

  if (el.tagName === "a") return sanitizeLink(el, ctx);
  if (el.tagName === "img") return sanitizeImage(el);
  if (el.tagName === "input") {
    return [
      {
        ...el,
        properties: {
          type: "checkbox",
          checked: el.properties.checked === true,
          disabled: true,
        },
      },
    ];
  }
  if (HEADING.test(el.tagName) && stringProp(el, "id") === undefined) {
    el.properties.id = ctx.prefix + ctx.slugger.slug(textOf(children));
  }
  return [el];
}

function linkTo(href: string, children: ElementContent[], el?: Element) {
  const link: Element = {
    type: "element",
    tagName: "a",
    properties: {
      ...(el?.properties ?? {}),
      href,
      target: "_blank",
      rel: ["noopener", "noreferrer"],
    },
    children,
  };
  return link;
}

function sanitizeLink(el: Element, ctx: Context): ElementContent[] {
  const href = stringProp(el, "href");
  const url = href === undefined ? { kind: "none" as const } : classify(href);
  switch (url.kind) {
    case "fragment": {
      // remark-rehype's footnote links already carry the prefix.
      const own = url.fragment.startsWith(ctx.prefix);
      const target = own ? url.fragment : ctx.prefix + url.fragment;
      return [{ ...el, properties: { ...el.properties, href: `#${target}` } }];
    }
    case "http":
    case "other":
      return [linkTo(url.url, el.children, el)];
    default:
      // A refused or relative link keeps its text and loses the link.
      return el.children;
  }
}

function sanitizeImage(el: Element): ElementContent[] {
  const src = stringProp(el, "src");
  const alt = stringProp(el, "alt") ?? "";
  const url = src === undefined ? { kind: "none" as const } : classify(src);
  if (url.kind === "data" && RASTER_DATA_IMAGE.test(url.url)) {
    return [
      {
        ...el,
        properties: { src: url.url, alt, loading: "lazy" },
      },
    ];
  }
  // The page's CSP refuses remote images: an http(s) image is a link the reader
  // may open, never a load the page makes by itself.
  if (url.kind === "http") {
    return [
      linkTo(url.url, [{ type: "text", value: alt === "" ? url.url : alt }]),
    ];
  }
  return alt === "" ? [] : [{ type: "text", value: alt }];
}

/**
 * Markdown as a hast tree, safe to render. `idPrefix` keeps two notes on one
 * page from sharing heading ids; `#frag` links are rewritten to match.
 */
export function notesToHast(markdown: string, idPrefix: string): Root {
  const processor = unified()
    .use(remarkParse)
    .use(remarkGfm)
    .use(rawHtmlAsText)
    .use(remarkRehype, { clobberPrefix: idPrefix });
  const tree = processor.runSync(processor.parse(markdown));
  const ctx: Context = { prefix: idPrefix, slugger: new GithubSlugger() };
  return {
    ...tree,
    children: sanitizeChildren(
      tree.children.filter((c) => c.type !== "doctype"),
      ctx,
    ),
  };
}
