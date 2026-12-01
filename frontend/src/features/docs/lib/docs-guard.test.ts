import { describe, expect, it } from "vitest";
import DOCS from "virtual:nexara-docs";
import { HELP_TOPICS } from "@/lib/help-topics";

// The real docs/ files as the build parses them, against the page's map of
// them: a section added to the admin guide, a heading renamed under a "?" link,
// a link to a missing anchor or raw HTML the page drops fails here, as GitLab's
// documentation-link linters fail its build.
describe("the Documentation page's map of docs/", () => {
  it("shows every section, heading and link of the two files as written", () => {
    expect(DOCS.problems).toEqual([]);
  });

  it("opens every help topic at a heading in its own chapter", () => {
    const wrong = Object.entries(HELP_TOPICS).filter(
      ([, { chapter, anchor }]) => {
        const doc = DOCS.chapters.find((c) => c.id === chapter)?.doc;
        return (
          doc === undefined || DOCS.anchors[`${doc}#${anchor}`] !== chapter
        );
      },
    );
    expect(wrong.map(([topic]) => topic)).toEqual([]);
  });
});
