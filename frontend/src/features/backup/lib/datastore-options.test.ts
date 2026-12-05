import { describe, expect, it } from "vitest";
import {
  THRESHOLD_KEYS,
  conflictingTasks,
  TUNING_KEYS,
  flagOptionChange,
  maintenanceChange,
  maintenanceLabel,
  notificationsChange,
  parseMaintenance,
  parseNotify,
  printMaintenance,
  printNotify,
  readKeys,
  textOptionChange,
  thresholdsChange,
  tuningChange,
  type NotifyChoices,
  type ThresholdKey,
  type TuningKey,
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

// maintenance-mode is PBS's quoted property string: a message is quoted with
// its quotes escaped (MaintenanceOptions.js), and read back whole, commas and
// all, for the panel's "Read only: <message>" (13.16).
describe("maintenance-mode", () => {
  it("prints a message holding a quote escaped", () => {
    expect(printMaintenance("read-only", 'a "b"')).toBe(
      'type=read-only,message="a \\"b\\""',
    );
  });

  it.each([
    ["type=offline", { type: "offline", message: "" }],
    [
      'type=read-only,message="disk \\"a\\", then b"',
      { type: "read-only", message: 'disk "a", then b' },
    ],
    ["offline,message=swap", { type: "offline", message: "swap" }],
  ])("reads %s", (mode, expected) => {
    expect(parseMaintenance(mode)).toEqual(expected);
  });

  // The panel names the mode in words, not PBS's property string (13.16).
  it.each([
    ['type=read-only,message="disk swap"', "Read only: disk swap"],
    ["type=delete", "Being removed"],
  ])("labels %s", (mode, expected) => {
    expect(maintenanceLabel(mode)).toBe(expected);
  });

  it("changes nothing for what reads as stored, however PBS quoted it", () => {
    expect(
      maintenanceChange("type=offline,message=swap", "offline", "swap"),
    ).toEqual({});
    expect(maintenanceChange("type=offline", "", "")).toEqual({
      delete: ["maintenance-mode"],
    });
  });
});

it("deletes tuning when every field is back at its default", () => {
  const defaults = Object.fromEntries(
    TUNING_KEYS.map((k) => [k, ""]),
  ) as Record<TuningKey, string>;
  expect(tuningChange("chunk-order=none,sync-level=file", defaults)).toEqual({
    delete: ["tuning"],
  });
});

// An edit keeps the keys it shows no field for, an emptied field leaves its key
// out, and nothing left deletes the option; an emptied schedule is a delete.
it.each([
  [
    "a limit set beside one already there",
    "s3-get=1000",
    { "s3-upload": "10GiB" },
    { "notification-thresholds": "s3-get=1000,s3-upload=10GiB" },
  ],
  [
    "a limit emptied",
    "s3-get=1000,s3-upload=10GiB",
    { "s3-get": "" },
    { "notification-thresholds": "s3-upload=10GiB" },
  ],
  [
    "the last limit emptied",
    "s3-get=1000",
    { "s3-get": "" },
    { delete: ["notification-thresholds"] },
  ],
  ["nothing moved", "s3-get=1000", {}, {}],
])("thresholds: %s", (_name, stored, edit, want) => {
  const fields = {
    ...readKeys(stored, THRESHOLD_KEYS),
    ...edit,
  } as Record<ThresholdKey, string>;
  expect(thresholdsChange(stored, fields)).toEqual(want);
});

it("deletes the counter reset schedule once it is emptied", () => {
  expect(textOptionChange("counter-reset-schedule", "monthly", "")).toEqual({
    delete: ["counter-reset-schedule"],
  });
});

// PBS counts a read as conflicting only for the modes that need the datastore idle.
describe("conflictingTasks", () => {
  it.each([
    ["type=read-only", 2],
    ["type=offline", 5],
    ['type=unmount,message="x"', 5],
  ])("%s waits on %d tasks", (mode, want) => {
    expect(conflictingTasks(mode, { read: 3, write: 2 })).toBe(want);
  });
});
