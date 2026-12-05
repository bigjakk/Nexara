import { describe, expect, it } from "vitest";
import {
  NO_APT_FILTERS,
  aptStatus,
  changelogRange,
  durationText,
  filterHistory,
  releaseChanges,
} from "./apt-history";
import type { AptHistoryEntry } from "../types/apt-history";

const entry = (over: Partial<AptHistoryEntry>): AptHistoryEntry => ({
  packages: [],
  "start-index": 0,
  "start-time": 1764100000,
  ...over,
});

// APTUtils.statusHtml: an error is Failed whatever else is set; without an end
// time the running flag tells Running from Interrupted (and unknown is Interrupted).
it.each([
  [{ error: "dpkg returned 1", "end-time": 1764100010 }, "failed"],
  [{ "end-time": 1764100010 }, "ok"],
  [{ running: true }, "running"],
  [{ running: false }, "interrupted"],
  [{}, "interrupted"],
] as const)("%j is %s", (over, status) => {
  expect(aptStatus(entry(over))).toBe(status);
});

it.each([
  [0.4, "<1s"],
  [45, "45s"],
  [125, "2m 5s"],
  [3662, "1h 1m 2s"],
])("%d s reads %s", (seconds, text) => {
  expect(durationText(seconds)).toBe(text);
});

// releaseChanges names the release a base package moved to, with the epoch
// stripped, and ignores an unchanged major or another package.
it("names a Debian major upgrade and nothing else", () => {
  const change = (pkg: string, from: string, to: string) => ({
    action: "upgrade",
    package: pkg,
    "old-version": from,
    "new-version": to,
  });
  expect(
    releaseChanges([
      change("base-files", "12.4+deb12u9", "13.8"),
      change("ceph-base", "1:19.2.0-pve1", "1:19.2.1-pve1"),
      change("bash", "5.1", "5.2"),
    ]),
  ).toEqual(["Debian 12 → 13"]);
});

describe("filterHistory", () => {
  const entries = [
    entry({ "start-time": 100, "command-line": "apt-get upgrade" }),
    entry({
      "start-time": 100,
      "start-index": 1,
      error: "boom",
      packages: [{ action: "upgrade", package: "pve-manager" }],
    }),
    entry({ "start-time": 200, running: true }),
  ];

  it("lists the newest first, by start time and then index", () => {
    expect(
      filterHistory(entries, NO_APT_FILTERS).map(
        (e) => `${String(e["start-time"])}.${String(e["start-index"])}`,
      ),
    ).toEqual(["200.0", "100.1", "100.0"]);
  });

  it("keeps what passes the status, package and search filters", () => {
    expect(
      filterHistory(entries, { ...NO_APT_FILTERS, status: "failed" }),
    ).toHaveLength(1);
    expect(
      filterHistory(entries, { ...NO_APT_FILTERS, packages: "pve, qemu" }),
    ).toHaveLength(1);
    expect(
      filterHistory(entries, { ...NO_APT_FILTERS, search: "GET UPG" }),
    ).toHaveLength(1);
  });
});

// The Changelog of a change opens at Proxmox's range: from the old version for
// an upgrade, from the new for a downgrade (the entries it reverted), from the
// start for anything else; up to the new version, or the old for a downgrade.
it.each([
  ["upgrade", "1.0", "2.0", { since: "1.0", to: "2.0" }],
  ["downgrade", "2.0", "1.0", { since: "1.0", to: "2.0" }],
  ["reinstall", "1.0", "1.0", { since: "", to: "1.0" }],
  ["install", undefined, "1.0", { since: "", to: "1.0" }],
])("a %s from %s to %s opens at %j", (action, from, to, range) => {
  expect(
    changelogRange({
      action,
      package: "pkg",
      ...(from ? { "old-version": from } : {}),
      "new-version": to,
    }),
  ).toEqual(range);
});
