import { describe, expect, it } from "vitest";
import {
  JOURNAL_MAX_LINES,
  journalLineText,
  journalQuery,
  keepNewest,
  NO_JOURNAL_FILTERS,
  spanEntries,
  type JournalEntry,
  type JournalFilters,
  type JournalRead,
} from "./journal";

// The reads Proxmox's JournalView makes: kernel-only leaves out the unit and
// identifier, and only the first read asks for the filters' choices.
describe("journalQuery", () => {
  const filters: JournalFilters = {
    priority: "3",
    unit: "pveproxy",
    identifier: "pve*",
    kernel: false,
  };
  it.each<[string, JournalRead, JournalFilters, boolean, string]>([
    [
      "the newest page, first read",
      { kind: "newest" },
      NO_JOURNAL_FILTERS,
      true,
      "structured=1&lastentries=500&identifiers=1&units=1",
    ],
    [
      "older, filtered",
      { kind: "before", cursor: "c1" },
      filters,
      false,
      "structured=1&lastentries=500&endcursor=c1&priority=3&service=pve*&unit=pveproxy",
    ],
    [
      "newer, kernel only",
      { kind: "after", cursor: "c2" },
      { ...filters, kernel: true },
      false,
      "structured=1&startcursor=c2&priority=3&kernel=1",
    ],
    [
      "a span, as its newest lines before until",
      { kind: "span", since: 100, until: 200 },
      NO_JOURNAL_FILTERS,
      false,
      "structured=1&until=200&lastentries=5000",
    ],
  ])("%s", (_, read, f, withChoices, want) => {
    expect(
      decodeURIComponent(journalQuery(read, f, withChoices).toString()),
    ).toBe(want);
  });
});

// A span is read as its newest lines, so the read can reach back before the
// span (dropped), and only a full read wholly inside it may hide earlier lines.
describe("spanEntries", () => {
  const at = (sec: number, reboot = false): JournalEntry => ({
    time_us: sec * 1_000_000,
    ...(reboot ? { reboot: true } : {}),
  });
  const full = (from: number) =>
    Array.from({ length: JOURNAL_MAX_LINES }, (_, i) => at(from + i));
  it.each<[string, JournalEntry[], number, boolean]>([
    ["drops the lines before the span", [at(99), at(100), at(150)], 2, false],
    ["nothing in the span", [at(50), at(60)], 0, false],
    ["a full read inside the span", full(100), JOURNAL_MAX_LINES, true],
    ["a full read reaching before it", full(99), JOURNAL_MAX_LINES - 1, false],
    [
      "a reboot mark is not a line",
      full(100).map((e, i) => (i === 2500 ? at(2600, true) : e)),
      JOURNAL_MAX_LINES,
      false,
    ],
  ])("%s", (_, entries, kept, more) => {
    const got = spanEntries(entries, 100);
    expect(got.entries).toHaveLength(kept);
    expect(got.more).toBe(more);
  });
});

// A line reads as journalctl writes it, and a message's continuation lines
// are indented under where the message starts.
it.each([
  [
    { time_us: 1, identifier: "kernel", message: "eth0 up" },
    undefined,
    "T kernel: eth0 up",
  ],
  [
    { time_us: 1, identifier: "sshd", pid: 42, message: "a\nb" },
    "pve-01",
    `T pve-01 sshd[42]: a\n${" ".repeat(19)}b`,
  ],
])("journalLineText %#", (entry, host, want) => {
  expect(journalLineText(entry, "T", host)).toBe(want);
});

// The view keeps at most JOURNAL_MAX_LINES: past it the oldest go, keys stay
// with their lines, and paging back ends (its cursor went with them).
it.each([
  {
    length: JOURNAL_MAX_LINES,
    kept: JOURNAL_MAX_LINES,
    key0: 7,
    trimmed: false,
  },
  {
    length: JOURNAL_MAX_LINES + 3,
    kept: JOURNAL_MAX_LINES,
    key0: 10,
    trimmed: true,
  },
])(
  "keepNewest of $length lines keeps $kept",
  ({ length, kept, key0, trimmed }) => {
    const lines = Array.from({ length }, (_, i) => ({ time_us: i }));
    const got = keepNewest({ lines, key0: 7, trimmed: false });
    expect([
      got.lines.length,
      got.lines[0]?.time_us,
      got.key0,
      got.trimmed,
    ]).toEqual([kept, length - kept, key0, trimmed]);
  },
);
