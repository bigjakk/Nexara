import { describe, expect, it } from "vitest";
import { setAllowed } from "./denied-permissions";

const BACKUPS = [
  "backup.read",
  "backup.create",
  "backup.restore",
  "backup.delete",
];

// The same closure the server applies (portal.NormalizeDenied), so what is shown is what is stored.
describe("setAllowed", () => {
  it.each([
    ["one action off", [], ["backup.create"], false, ["backup.create"]],
    ["a read off takes what needs it", [], ["backup.read"], false, BACKUPS],
    [
      "one back on brings its read, and only that",
      BACKUPS,
      ["backup.restore"],
      true,
      ["backup.create", "backup.delete"],
    ],
    [
      "a whole area on leaves the others",
      ["control.console", ...BACKUPS],
      BACKUPS,
      true,
      ["control.console"],
    ],
  ])("%s", (_name, denied, permissions, on, want) => {
    expect(setAllowed(denied, permissions, on)).toEqual(want);
  });
});
