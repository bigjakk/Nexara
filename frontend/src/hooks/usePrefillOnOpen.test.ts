import { expect, it } from "vitest";
import { act, renderHook } from "@testing-library/react";
import { useState } from "react";
import { usePrefillOnOpen } from "./usePrefillOnOpen";

interface Render {
  open: boolean;
  suggestion?: string;
}

/** A dialog's field and the prefill on it. */
function useField({ open, suggestion }: Render) {
  const [value, setValue] = useState("");
  usePrefillOnOpen(open, suggestion, value, setValue);
  return { value, setValue };
}

// Each step renders the dialog (open, and what the query has answered) or sets
// the field as the user (or the dialog's reset on close) does; then the field
// shows the value given.
it.each<[string, [Render | { typed: string }, string][]]>([
  [
    "leaves a field the user emptied empty, though the suggestion answers again",
    [
      [{ open: true, suggestion: "100" }, "100"],
      [{ typed: "" }, ""],
      [{ open: true, suggestion: "101" }, ""],
    ],
  ],
  [
    "keeps what was typed before the suggestion came",
    [
      [{ open: true }, ""],
      [{ typed: "123" }, "123"],
      [{ open: true, suggestion: "100" }, "123"],
    ],
  ],
  [
    "fills it again on the next opening",
    [
      [{ open: true, suggestion: "100" }, "100"],
      [{ open: false }, "100"],
      [{ typed: "" }, ""],
      [{ open: true, suggestion: "101" }, "101"],
    ],
  ],
])("%s", (_name, steps) => {
  const { result, rerender } = renderHook(useField, {
    initialProps: { open: false },
  });
  for (const [step, shows] of steps) {
    if ("typed" in step) {
      act(() => {
        result.current.setValue(step.typed);
      });
    } else {
      rerender(step);
    }
    expect(result.current.value).toBe(shows);
  }
});
