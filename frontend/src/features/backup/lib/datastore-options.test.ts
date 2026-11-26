import { describe, expect, it } from "vitest";
import {
  flagOptionChange,
  notificationsChange,
  parseNotify,
  printNotify,
  textOptionChange,
  type NotifyChoices,
} from "./datastore-options";

const DEFAULTS: NotifyChoices = { verify: "", sync: "", prune: "", gc: "" };

describe("printNotify", () => {
  // Edited in place, as lib/property-string.ts does: a kind PBS's editor has
  // no field for stays where it was, and Default removes a kind's segment.
  it.each([
    ["sets a kind", undefined, { gc: "error" }, "gc=error"],
    [
      "replaces in place, removes a default, keeps what it has no field for",
      "gc=never,sync=always,foo=bar",
      { gc: "error", verify: "never" },
      "gc=error,foo=bar,verify=never",
    ],
    [
      "leaves an untouched string as it was",
      "sync=always, gc=error",
      { sync: "always", gc: "error" },
      "sync=always, gc=error",
    ],
    ["nothing left", "gc=never", {}, ""],
  ])("%s", (_, stored, choices, expected) => {
    expect(printNotify(stored, { ...DEFAULTS, ...choices })).toBe(expected);
  });

  it("reads each kind back", () => {
    expect(parseNotify("gc=never,prune=always")).toEqual({
      ...DEFAULTS,
      gc: "never",
      prune: "always",
    });
  });
});

// A change names only what moved; what PBS's editors clear (an emptied text,
// an unticked flag, every notify kind at Default) is a delete.
it.each([
  [
    "a comment left as it was",
    textOptionChange("comment", "notes", "notes "),
    {},
  ],
  [
    "a comment emptied",
    textOptionChange("comment", "notes", ""),
    { delete: ["comment"] },
  ],
  [
    "a schedule set",
    textOptionChange("gc-schedule", undefined, "daily"),
    { "gc-schedule": "daily" },
  ],
  [
    "verify-new ticked",
    flagOptionChange("verify-new", undefined, true),
    { "verify-new": true },
  ],
  [
    "verify-new unticked",
    flagOptionChange("verify-new", true, false),
    { delete: ["verify-new"] },
  ],
  [
    "notify back at its defaults, the recipient emptied",
    notificationsChange(
      { name: "datastore01", notify: "gc=never", "notify-user": "alice@pbs" },
      { mode: "notification-system", recipient: "", choices: DEFAULTS },
      "4.2.14",
    ),
    { delete: ["notify-user", "notify"] },
  ],
  [
    "legacy mail chosen where no mode was set",
    notificationsChange(
      { name: "datastore01" },
      {
        mode: "legacy-sendmail",
        recipient: "",
        choices: { ...DEFAULTS, prune: "always" },
      },
      "4.2.14",
    ),
    { "notification-mode": "legacy-sendmail", notify: "prune=always" },
  ],
  // No mode meant legacy-sendmail until PBS 4.0.2, so choosing global
  // settings there is a change, and from 4.0.2 none.
  [
    "global settings chosen where no mode means legacy mail (PBS 4.0.1)",
    notificationsChange(
      { name: "datastore01" },
      { mode: "notification-system", recipient: "", choices: DEFAULTS },
      "4.0.1",
    ),
    { "notification-mode": "notification-system" },
  ],
  [
    "global settings kept where no mode means them (PBS 4.0.2)",
    notificationsChange(
      { name: "datastore01" },
      { mode: "notification-system", recipient: "", choices: DEFAULTS },
      "4.0.2",
    ),
    {},
  ],
])("%s", (_, change, expected) => {
  expect(change).toEqual(expected);
});
