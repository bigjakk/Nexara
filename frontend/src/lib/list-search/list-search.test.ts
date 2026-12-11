import { describe, expect, it } from "vitest";
import {
  countWith,
  filterRows,
  offeredFields,
  relaxations,
  toggleValue,
  valueCounts,
  withFilter,
} from "./engine";
import { parseTyped } from "./parse";
import { suggest } from "./suggest";
import { wordRanges } from "./word-ranges";
import type { EnumField, ListFilter } from "./types";
import { rows, schema, type Row } from "@/test/list-search.fixtures";

const names = (out: Row[]) => out.map((r) => r.name);
const statusField = schema.fields[0] as EnumField<Row>;
const nodeField = schema.fields[1] as EnumField<Row>;

describe("filterRows", () => {
  it.each<[string, string, ListFilter[], string[]]>([
    // Each word on its own: the old search matched "web prod" as one phrase.
    ["words anywhere", "web prod", [], ["web01", "linux01"]],
    ["any case", "PVE-02", [], ["web02", "linux01"]],
    ["name: is plain text", "name:win", [], ["win01"]],
    ["a filter being typed waits", "node:", [], names(rows)],
    ["a bound being typed waits", "cpu 80", [], names(rows)],
    // A filter typed in full applies before Enter makes it a chip.
    ["a typed filter applies", "-tag:prod web", [], ["web02"]],
    ["a spaced bound applies", "cpu > 50 web", [], ["web01"]],
    ["-word leaves out its rows", "-win ", [], ["web01", "web02", "linux01"]],
    // Joined with its chip as Enter will join them, not ANDed with it.
    [
      "a typed value joins its chip",
      "tag:web ",
      [{ field: "tag", op: "is", values: ["prod"] }],
      ["web01", "linux01"],
    ],
    ["is", "", [{ field: "status", op: "is", values: ["stopped"] }], ["web02"]],
    [
      "is not",
      "",
      [{ field: "status", op: "not", values: ["Stopped"] }],
      ["web01", "linux01", "win01"],
    ],
    [
      "values are any of",
      "",
      [{ field: "tag", op: "is", values: ["prod", "dev"] }],
      ["web01", "web02", "linux01"],
    ],
    // No reading meets no bound, either way.
    ["above", "", [{ field: "cpu", op: "gt", value: 50 }], ["web01", "win01"]],
    ["below", "", [{ field: "cpu", op: "lt", value: 50 }], ["linux01"]],
  ])("%s", (_, text, filters, want) => {
    expect(names(filterRows(schema, rows, { filters, text }))).toEqual(want);
  });
});

describe("parseTyped", () => {
  it.each<[string, ListFilter[], string]>([
    [
      "status:running",
      [{ field: "status", op: "is", values: ["Running"] }],
      "",
    ],
    [
      "State:RUNNING,stopped web",
      [{ field: "status", op: "is", values: ["Running", "Stopped"] }],
      "web",
    ],
    [
      "!status:stopped",
      [{ field: "status", op: "not", values: ["Stopped"] }],
      "",
    ],
    ["-status:off", [{ field: "status", op: "not", values: ["Stopped"] }], ""],
    // A part names every value holding it, as the old "contains" did.
    [
      "node:pve-0",
      [{ field: "node", op: "is", values: ["pve-02", "pve-01", "pve-03"] }],
      "",
    ],
    // Naming none, it is kept as typed: the empty list offers to remove it.
    ["node:nowhere", [{ field: "node", op: "is", values: ["nowhere"] }], ""],
    ["tags:prod", [{ field: "tag", op: "is", values: ["prod"] }], ""],
    ["cpu>80%", [{ field: "cpu", op: "gt", value: 80 }], ""],
    ["cpu > 80", [{ field: "cpu", op: "gt", value: 80 }], ""],
    ["uptime>1d", [{ field: "uptime", op: "gt", value: 86400 }], ""],
    ["uptime<2h", [{ field: "uptime", op: "lt", value: 7200 }], ""],
    ["-cpu>50", [{ field: "cpu", op: "lt", value: 50 }], ""],
    // A -word leaves out its rows, even when it is a value: a chip is a pick.
    ["-stopped", [], "-stopped"],
    ['name:"web 0" foo:bar', [], 'name:"web 0" foo:bar'],
  ])("%s", (text, filters, left) => {
    expect(parseTyped(schema, rows, text)).toEqual({ filters, text: left });
  });
});

// A value no row holds still takes the case the field spells it in.
it("spells a typed value no row holds as the field does", () => {
  const running = rows.filter((r) => r.status === "Running");
  expect(parseTyped(schema, running, "status:stopped").filters).toEqual([
    { field: "status", op: "is", values: ["Stopped"] },
  ]);
});

describe("suggest", () => {
  const first = (text: string) => {
    const out = suggest(schema, rows, { filters: [], text });
    return { out, item: out.groups[0]?.items[0] };
  };

  it.each<[string, ListFilter, number]>([
    ["pve-02", { field: "node", op: "is", values: ["pve-02"] }, 2],
    ["prod", { field: "tag", op: "is", values: ["prod"] }, 2],
    ["off", { field: "status", op: "is", values: ["Stopped"] }, 1],
    ["-sto", { field: "status", op: "not", values: ["Stopped"] }, 3],
    ["web cpu 80", { field: "cpu", op: "gt", value: 80 }, 1],
    ["cpu", { field: "cpu", op: "gt", value: 80 }, 1],
  ])("reads %s as a filter", (text, filter, count) => {
    expect(first(text).item).toMatchObject({ kind: "filter", filter, count });
  });

  it("offers every value holding a part as one filter, first", () => {
    const { out, item } = first("node:pve");
    expect(out.defaultFirst).toBe(true);
    expect(item).toMatchObject({ kind: "filter", any: true, count: 4 });
  });

  it("offers the hints and the fields on an empty box", () => {
    const { out } = first("");
    expect(out.groups.map((g) => g.key)).toEqual(["hints", "fields"]);
    expect(out.defaultFirst).toBe(false);
  });

  // Enter picks the first item only once a value is typed.
  it.each([
    ["node:", false],
    ["node:pv", true],
  ])("picks %s by default: %s", (text, want) => {
    expect(first(text).out.defaultFirst).toBe(want);
  });
});

describe("wordRanges", () => {
  it.each<[string, string[], [number, number][]]>([
    ["web01", ["web"], [[0, 3]]],
    [
      "Web-web",
      ["web"],
      [
        [0, 3],
        [4, 7],
      ],
    ],
    ["abcd", ["ab", "bc"], [[0, 3]]],
  ])("%s", (text, words, want) => {
    expect(wordRanges(text, words)).toEqual(want);
  });
});

describe("counts and fields", () => {
  it("counts a field's values without its own filter", () => {
    const query = {
      filters: [
        { field: "node", op: "is", values: ["pve-01"] },
      ] as ListFilter[],
      text: "",
    };
    expect(valueCounts(schema, rows, query, nodeField)).toEqual([
      { value: "pve-02", count: 2 },
      { value: "pve-01", count: 1 },
      { value: "pve-03", count: 1 },
    ]);
    expect(valueCounts(schema, rows, query, statusField)).toEqual([
      { value: "Running", count: 1 },
      { value: "Stopped", count: 0 },
    ]);
  });

  // Two bounds on a field: a preset replaces its own end and keeps the other.
  it("counts a bound with the field's other end kept", () => {
    const query = {
      filters: [
        { field: "cpu", op: "gt", value: 50 },
        { field: "cpu", op: "lt", value: 80 },
      ] as ListFilter[],
      text: "",
    };
    const above = { field: "cpu", op: "gt", value: 10 } as const;
    expect(countWith(schema, rows, query, above, 0)).toBe(2);
  });

  it("offers what to drop when nothing matches", () => {
    const filters: ListFilter[] = [
      { field: "status", op: "is", values: ["Stopped"] },
      { field: "tag", op: "is", values: ["prod"] },
    ];
    expect(relaxations(schema, rows, { filters, text: "" })).toEqual([
      { kind: "filter", index: 0, count: 2 },
      { kind: "filter", index: 1, count: 1 },
    ]);
  });

  it("offers only the fields that split the rows", () => {
    const onOne = rows.filter((r) => r.node === "pve-02");
    expect(offeredFields(schema, onOne).map((f) => f.key)).toEqual([
      "status",
      "tag",
      "cpu",
      "uptime",
    ]);
  });

  it("joins values of one field and drops a filter left empty", () => {
    const one = withFilter([], { field: "node", op: "is", values: ["pve-01"] });
    const two = withFilter(one, {
      field: "node",
      op: "is",
      values: ["pve-02"],
    });
    expect(two).toEqual([
      { field: "node", op: "is", values: ["pve-01", "pve-02"] },
    ]);
    expect(
      toggleValue(toggleValue(two, "node", "pve-01"), "node", "PVE-02"),
    ).toEqual([]);
  });
});
