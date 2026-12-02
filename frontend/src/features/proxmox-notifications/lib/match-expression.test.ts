import { describe, expect, it } from "vitest";
import {
  ExpressionError,
  buildSchedule,
  flatOf,
  flatToTree,
  parseExpression,
  parseSchedule,
  serializeExpression,
  treeErrors,
} from "./match-expression";
import {
  matcherCreateBody,
  matcherUpdateBody,
  matcherValuesOf,
} from "./matcher-form";

// proxmox-notify's api_types/matcher/expression.rs test_matcher_deser, minified.
const EXAMPLE =
  '{"any-of":[{"match":{"type":"severity","severities":["info","notice"]}},' +
  '{"match":{"type":"field","field":"something","regex":"^abc$"}},' +
  '{"match":{"type":"field","field":"something","values":["a","b","c"]}},' +
  '{"match":{"type":"calendar","schedule":"sat,sun 10-14"}}]}';

describe("the expression tree", () => {
  it("round-trips Proxmox's own example, a not as an inverted node", () => {
    expect(serializeExpression(parseExpression(EXAMPLE))).toBe(EXAMPLE);
    const inverted = '{"not":{"all-of":[{"not":{"constant":false}},{"constant":false}]}}';
    const tree = parseExpression(inverted);
    expect(tree.invert).toBe(true);
    expect(serializeExpression(tree)).toBe(
      '{"not":{"all-of":[{"constant":true},{"constant":false}]}}',
    );
  });

  it("is what migrate-to-expression gives a flat matcher", () => {
    const flat = flatOf({
      mode: "any",
      "invert-match": true,
      "match-field": ["exact:type=vzdump,replication", "regex:hostname=^pve"],
      "match-severity": ["error,warning"],
      "match-calendar": ["mon..fri 08:00-18:00"],
    });
    // Calendars, then fields, then severities, as generate_expression_from_legacy_config.
    expect(serializeExpression(flatToTree(flat))).toBe(
      '{"not":{"any-of":[{"match":{"type":"calendar","schedule":"mon..fri 08:00-18:00"}},' +
        '{"match":{"type":"field","field":"type","values":["vzdump","replication"]}},' +
        '{"match":{"type":"field","field":"hostname","regex":"^pve"}},' +
        '{"match":{"type":"severity","severities":["error","warning"]}}]}}',
    );
    expect(serializeExpression(flatToTree(flatOf({})))).toBe('{"constant":true}');
  });

  it.each([
    ["both regex and values", '{"match":{"type":"field","field":"f","regex":"x","values":["a"]}}'],
    ["an unknown node", '{"xor":[]}'],
    ["not JSON", "{"],
  ])("refuses %s", (_what, text) => {
    expect(() => parseExpression(text)).toThrow(ExpressionError);
  });

  it("names an empty group and an empty field rule as errors", () => {
    expect(treeErrors(parseExpression('{"all-of":[]}'))).toEqual(["group"]);
    expect(
      treeErrors(parseExpression('{"match":{"type":"field","field":"","values":[]}}')),
    ).toEqual(["field"]);
  });

  it("builds and reads the calendar builder's schedules", () => {
    const days = ["mon", "tue", "wed", "thu", "fri"];
    expect(buildSchedule(days, "08:00", "18:00")).toBe("mon..fri 08:00-18:00");
    expect(buildSchedule(["mon", "wed"], "08:00", "18:00")).toBe("mon,wed 08:00-18:00");
    expect(parseSchedule("mon..fri 08:00-18:00")).toEqual({ days, start: "08:00", end: "18:00" });
    expect(parseSchedule("sat,sun 10-14")).toBeNull();
  });
});

describe("a matcher's requests", () => {
  const read = {
    "match-severity": ["error"],
    target: ["hook01"],
    comment: "old",
  };

  it("an update sends only what changed, and an expression clears the flat options", () => {
    const opened = matcherValuesOf(read, true);
    const sameRules = matcherUpdateBody(opened, { ...opened, comment: "new" }, "d1");
    expect(sameRules).toEqual({ comment: "new", digest: "d1" });

    if (opened.rules.shape !== "tree") throw new Error("expected a tree");
    const moved = {
      ...opened,
      rules: { shape: "tree" as const, tree: { ...opened.rules.tree, invert: true } },
    };
    const body = matcherUpdateBody(opened, moved, "d1");
    expect(body["expression"]).toContain('"not"');
    expect(body["delete"]).toEqual([
      "match-field",
      "match-severity",
      "match-calendar",
      "mode",
      "invert-match",
    ]);
  });

  it("flat rules clear an emptied list, and a create sends only what is set", () => {
    const opened = matcherValuesOf(read, false);
    if (opened.rules.shape !== "flat") throw new Error("expected flat rules");
    const emptied = { ...opened, rules: { shape: "flat" as const, flat: { ...opened.rules.flat, rules: [] } } };
    expect(matcherUpdateBody(opened, emptied, "d1")).toEqual({
      delete: ["match-severity"],
      digest: "d1",
    });
    expect(matcherCreateBody("match01", opened)).toEqual({
      name: "match01",
      target: ["hook01"],
      comment: "old",
      "match-severity": ["error"],
    });
  });
});
