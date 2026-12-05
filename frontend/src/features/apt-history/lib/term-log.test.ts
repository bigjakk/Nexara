import { expect, it } from "vitest";
import { renderTermLog } from "./term-log";

const ESC = "\u001b";

// Each escape sets the whole style: 0 or an unknown code clears it, and the text
// between escapes keeps the style in force, markup included, as plain text.
it.each([
  [
    `${ESC}[1;31mX ${ESC}[0mdone`,
    [
      { text: "X ", styles: ["bold", "red"] },
      { text: "done", styles: [] },
    ],
  ],
  [`${ESC}[7;32mok`, [{ text: "ok", styles: ["green"] }]],
  [
    `${ESC}[2mold ${ESC}[36mnew`,
    [
      { text: "old ", styles: ["dim"] },
      { text: "new", styles: ["cyan"] },
    ],
  ],
  ["<b>x</b>", [{ text: "<b>x</b>", styles: [] }]],
  ["", []],
])("%j renders as %j", (output, segments) => {
  expect(renderTermLog(output)).toEqual(segments);
});
