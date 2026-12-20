import { render, screen } from "@testing-library/react";
import type { Root } from "hast";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { notesToHast } from "@/lib/markdown-notes";
import { parseNotesOffThread } from "@/lib/notes-off-thread";
import { MAX_PARSED_NOTES_CHARS, MarkdownNotes } from "./MarkdownNotes";
import { preloadMarkdownNotes } from "@/test/lazy-chunks";

vi.mock("@/lib/notes-off-thread", () => ({ parseNotesOffThread: vi.fn() }));

const long = `**bold**${" x".repeat(MAX_PARSED_NOTES_CHARS)}`;

beforeEach(() => {
  vi.mocked(parseNotesOffThread).mockReset();
});

describe("MarkdownNotes", () => {
  // A crafted 64 KiB note takes the parser tens of seconds, so a long one is
  // parsed in a worker within a budget, never on the page's thread. The short
  // note beside it settles the lazy chunk, so a parse here would show too.
  it.each([
    ["formats it when the worker does", notesToHast(long, "notes-"), true],
    ["shows it plain when the worker does not", null, false],
  ])(
    "for a note past the limit, %s",
    async (_, tree: Root | null, formatted) => {
      await preloadMarkdownNotes();
      vi.mocked(parseNotesOffThread).mockReturnValue({
        result: Promise.resolve(tree),
        cancel: vi.fn(),
      });
      render(
        <>
          <div data-testid="long">
            <MarkdownNotes text={long} />
          </div>
          <MarkdownNotes text="**short** note" />
        </>,
      );

      expect(
        await screen.findByText("short", { selector: "strong" }),
      ).toBeTruthy();
      const shown = screen.getByTestId("long");
      if (formatted) {
        expect(await screen.findByText("bold", { selector: "strong" })).toBe(
          shown.querySelector("strong"),
        );
      } else {
        expect(await screen.findByText(/shown as plain text/)).toBeTruthy();
        expect(shown.querySelector("strong")).toBeNull();
        expect(shown.textContent).toContain("**bold**");
      }
      expect(parseNotesOffThread).toHaveBeenCalledTimes(1);
    },
  );
});
