import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { MAX_PARSED_NOTES_CHARS, MarkdownNotes } from "./MarkdownNotes";
import { preloadMarkdownNotes } from "@/test/lazy-chunks";

describe("MarkdownNotes", () => {
  // A parse of a crafted 64 KiB note takes tens of seconds, so a long note is
  // plain text and never reaches the parser. The short note beside it settles
  // the lazy parser: by the time it renders, a parsed long one would show too.
  it("shows a note past the limit as plain text, unparsed", async () => {
    await preloadMarkdownNotes();
    const long = `**bold**${" x".repeat(MAX_PARSED_NOTES_CHARS)}`;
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
    expect(shown.querySelector("strong")).toBeNull();
    expect(shown.textContent).toContain("**bold**");
    expect(shown.textContent).toContain("shown as plain text");
  });
});
