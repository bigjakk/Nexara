import type { Element, Nodes } from "hast";
import { describe, expect, it } from "vitest";

import { notesToHast } from "./markdown-notes";

function elements(node: Nodes, out: Element[] = []): Element[] {
  if (node.type === "element") out.push(node);
  if ("children" in node) for (const c of node.children) elements(c, out);
  return out;
}

function text(node: Nodes): string {
  if (node.type === "text") return node.value;
  return "children" in node ? node.children.map(text).join("") : "";
}

const PNG = "data:image/png;base64,iVBORw0KGgo=";
const P = "n1-";

// Each row: markdown, the tags it must produce, the tags it must not, and text it shows.
describe("notesToHast", () => {
  it.each([
    ["emphasis", "**b**", ["strong"], [], "b"],
    ["a GFM table", "|a|\n|-|\n|1|", ["table"], [], "a 1"],
    ["javascript: link", "[x](javascript:alert(1))", [], ["a"], "x"],
    [
      "a scheme split by a tab",
      "[x](<java&#9;script:alert(1)>)",
      [],
      ["a"],
      "x",
    ],
    ["data: link", "[x](data:text/html;base64,AAAA)", [], ["a"], "x"],
    ["relative link", "[x](/relative)", [], ["a"], "x"],
    ["protocol-relative link", "[x](//example.com/p)", [], ["a"], "x"],
    ["https link", "[x](https://example.com)", ["a"], [], "x"],
    ["rdp link", "[x](rdp://192.0.2.10)", ["a"], [], "x"],
    [
      "remote image",
      "![alt](https://example.com/i.png)",
      ["a"],
      ["img"],
      "alt",
    ],
    [
      "javascript: image",
      "![alt](javascript:alert(1))",
      [],
      ["img", "a"],
      "alt",
    ],
    [
      "svg data image",
      "![alt](data:image/svg+xml;base64,AAAA)",
      [],
      ["img"],
      "alt",
    ],
    ["raster data image", `![alt](${PNG})`, ["img"], ["a"], ""],
    ["raw HTML", "<b>x</b>", [], ["b"], "<b>x</b>"],
    [
      "raw script",
      "<script>alert(1)</script>",
      [],
      ["script"],
      "<script>alert(1)</script>",
    ],
    ["a comment", "a\n\n<!-- meta -->", [], [], "a"],
  ] as const)("%s", (_, md, has, lacks, shown) => {
    const tree = notesToHast(md, P);
    const tags = elements(tree).map((e) => e.tagName);
    for (const t of has) expect(tags).toContain(t);
    for (const t of lacks) expect(tags).not.toContain(t);
    expect(text(tree).replace(/\s+/g, " ").trim()).toBe(shown);
  });

  it("does not pad a wide table's short rows into millions of cells", () => {
    const cols = 1024;
    const md = `${"|a".repeat(cols)}\n${"|-".repeat(cols)}\n${"a\n".repeat(2046)}`;
    expect(elements(notesToHast(md, P)).length).toBeLessThan(20_000);
  });

  it("opens links in a new tab without opener, and keeps the image's data URL", () => {
    const link = elements(notesToHast("[x](https://example.com)", P))[1];
    expect(link?.properties).toMatchObject({
      href: "https://example.com",
      target: "_blank",
      rel: ["noopener", "noreferrer"],
    });
    const img = elements(notesToHast(`![a](${PNG})`, P)).find(
      (e) => e.tagName === "img",
    );
    expect(img?.properties.src).toBe(PNG);
  });

  it("prefixes heading ids and rewrites #fragment links to match", () => {
    const tree = notesToHast("# Title\n\n[go](#title)", P);
    const els = elements(tree);
    expect(els.find((e) => e.tagName === "h1")?.properties.id).toBe("n1-title");
    expect(els.find((e) => e.tagName === "a")?.properties.href).toBe(
      "#n1-title",
    );
  });
});
