import { describe, expect, it } from "vitest";
import type { Element, Root } from "hast";
import type { ChapterDef } from "./chapters";
import {
  buildSearchIndex,
  githubRef,
  linkTarget,
  pickChapter,
  searchGuide,
} from "./guide";
import { buildDocsData, resolveDocLink } from "./model";

const GUIDE = [
  "# Title",
  "",
  "## Table of Contents",
  "",
  "- [A & B](#a--b)",
  "",
  "## A & B",
  "",
  "Intro text about pools.",
  "",
  "[who]: #permissions",
  "",
  "### Permissions",
  "",
  "Who may act.",
  "",
  "```",
  "## not a heading",
  "```",
  "",
  "---",
  "",
  "## Second",
  "",
  "### Permissions",
  "",
  "Again, with `code`.",
  "",
  "### `FOO_BAR` setting",
  "",
  "See [the first](#a--b), [install](installation.md#setup) and [who].",
  "",
].join("\n");
const INSTALL = ["# Install", "", "## Setup", "", "Run it.", ""].join("\n");
const SOURCES = { "admin-guide": GUIDE, installation: INSTALL };
const DEFS: ChapterDef[] = [
  { id: "one", title: "One", doc: "admin-guide", sections: ["a--b"] },
  { id: "two", title: "Two", doc: "admin-guide", sections: ["second"] },
  { id: "inst", title: "Install", doc: "installation", sections: "all" },
];
const data = buildDocsData(SOURCES, DEFS);

function elements(tree: Root | Element, tag?: string): Element[] {
  return tree.children.flatMap((n) =>
    n.type === "element"
      ? [
          ...(tag === undefined || n.tagName === tag ? [n] : []),
          ...elements(n, tag),
        ]
      : [],
  );
}

function section(chapter: number, index = 0): Root {
  const tree = data.chapters[chapter]?.sections[index]?.tree;
  if (tree === undefined) throw new Error("no such section");
  return tree;
}

describe("buildDocsData", () => {
  // GitHub slugs every heading of a file with one counter, so the second
  // "Permissions" is permissions-1 even though it sits in another section.
  it("gives headings GitHub's anchors, counted over the whole file", () => {
    expect(data.anchors).toEqual({
      "admin-guide#a--b": "one",
      "admin-guide#permissions": "one",
      "admin-guide#second": "two",
      "admin-guide#permissions-1": "two",
      "admin-guide#foo_bar-setting": "two",
      "installation#setup": "inst",
    });
    expect(
      elements(section(1)).flatMap((e) =>
        /^h\d$/.test(e.tagName) ? [e.properties["id"]] : [],
      ),
    ).toEqual(["second", "permissions-1", "foo_bar-setting"]);
    expect(data.problems).toEqual([]);
  });

  it("ends a section before the file's --- separator", () => {
    expect(
      section(0)
        .children.filter((n) => n.type === "element")
        .at(-1),
    ).toMatchObject({ tagName: "pre" });
  });

  it("writes each link as the page opens it", () => {
    expect(elements(section(1), "a").map((a) => a.properties["href"])).toEqual([
      "/docs/one#a--b",
      "/docs/inst#setup",
      // A reference whose definition sits in another section.
      "/docs/one#permissions",
    ]);
  });

  it("reports what the page would not show as written", () => {
    const broken = buildDocsData(
      {
        "admin-guide": [
          "## A & B",
          "",
          "<details>",
          "",
          "<!-- a comment is fine -->",
          "",
          "![shot](shot.png) [gone](#gone) [run](javascript:alert(1)) [^1]",
          "",
          "[^1]: A note.",
          "",
          "## Orphan",
          "",
        ].join("\n"),
        installation: INSTALL,
      },
      [
        {
          id: "one",
          title: "One",
          doc: "admin-guide",
          sections: ["a--b", "nope"],
        },
        { id: "inst", title: "Install", doc: "installation", sections: "all" },
      ],
    );
    expect(broken.problems).toEqual([
      'one: no section "nope" in admin-guide',
      "admin-guide.md:3: raw HTML is not shown: <details>",
      "admin-guide.md:7: images are not shown",
      "admin-guide.md:7: no heading for the link #gone",
      "admin-guide.md:7: a javascript: link is not shown: javascript:alert(1)",
      "admin-guide.md:9: footnotes are not shown",
      "admin-guide#orphan is in no chapter",
    ]);
  });
});

describe("resolveDocLink", () => {
  it.each([
    ["#a--b", "admin-guide", { href: "/docs/one#a--b" }],
    ["#permissions-1", "admin-guide", { href: "/docs/two#permissions-1" }],
    ["installation.md#setup", "admin-guide", { href: "/docs/inst#setup" }],
    ["./installation.md", "admin-guide", { href: "/docs/inst" }],
    ["admin-guide.md#second", "installation", { href: "/docs/two#second" }],
    [
      "api-reference.md#tokens",
      "admin-guide",
      { href: "docs/api-reference.md#tokens" },
    ],
    [
      "../frontend/src/locales/CONTRIBUTING.md",
      "admin-guide",
      { href: "frontend/src/locales/CONTRIBUTING.md" },
    ],
    [
      "#missing",
      "admin-guide",
      {
        href: "docs/admin-guide.md#missing",
        problem: "no heading for the link #missing",
      },
    ],
    ["https://example.com/x", "admin-guide", { href: "https://example.com/x" }],
    ["//example.com/x", "admin-guide", { href: "https://example.com/x" }],
    // The URL parser drops the tab, so the scheme is foo:, not a path.
    [
      "fo\to:Xjavascript:alert(1)",
      "admin-guide",
      {
        href: "",
        problem: "a foo: link is not shown: fo\to:Xjavascript:alert(1)",
      },
    ],
    [
      "javascript:alert(1)",
      "admin-guide",
      {
        href: "",
        problem: "a javascript: link is not shown: javascript:alert(1)",
      },
    ],
  ] as const)("%s from %s", (url, from, want) => {
    expect(resolveDocLink(url, from, data)).toEqual(want);
  });
});

describe("the page's reading of the build", () => {
  it.each([
    ["/docs/one#a--b", { to: "/docs/one#a--b" }],
    ["https://example.com/x", { href: "https://example.com/x" }],
    [
      "docs/api-reference.md#tokens",
      {
        href: "https://github.com/bigjakk/Nexara/blob/v1.19.0/docs/api-reference.md#tokens",
      },
    ],
    [
      "//example.com/x",
      { href: "https://github.com/bigjakk/Nexara/blob/v1.19.0/example.com/x" },
    ],
    ["javascript:alert(1)", null],
    ["", null],
    [undefined, null],
  ])("opens %s", (href, want) => {
    expect(linkTarget(href, "v1.19.0")).toEqual(want);
  });

  it.each([
    ["1.19.0", "v1.19.0"],
    ["v1.19.0", "v1.19.0"],
    ["v1.19.0-dev", "master"],
    ["dev", "master"],
    [undefined, "master"],
  ])("opens repository files at the build's ref: %s", (version, ref) => {
    expect(githubRef(version)).toBe(ref);
  });

  it.each([
    ["two", "", "two"],
    ["gone", "", "one"],
    [undefined, "permissions-1", "two"],
    ["gone", "setup", "inst"],
    ["one", "permissions-1", "two"],
    ["two", "nope", "two"],
  ])("shows chapter %s at #%s as %s", (param, anchor, want) => {
    expect(pickChapter(data, param, anchor)?.id).toBe(want);
  });

  const index = buildSearchIndex(data.chapters);
  it.each([
    ["permissions", ["permissions", "permissions-1"]],
    ["pools", ["a--b"]],
    ["who act", ["permissions"]],
    ["  ", []],
  ])("searches for %s", (query, slugs) => {
    expect(searchGuide(index, query).map((h) => h.entry.slug)).toEqual(slugs);
  });
});
