/**
 * A notification matcher's rules, in both shapes Proxmox has.
 *
 * - The flat one: `match-field`, `match-severity` and `match-calendar` lists, a
 *   `mode` (all or any) and `invert-match`.
 * - The expression: a tree of all-of, any-of, one-of, not, constant and match
 *   nodes (proxmox-match-expression lib.rs; the leaves are proxmox-notify
 *   api_types/matcher/expression.rs), from pve-manager 9.2.26 on every node.
 *
 * The tree is edited as Proxmox's NotificationMatchExpressionEditPanel does:
 * "not" is a node's Invert flag, a constant is "Always match" (inverted, "Never
 * match"), and a group is all-of, any-of or one-of.
 */

export type GroupOp = "all-of" | "any-of" | "one-of";
export type MatchKind = "field" | "severity" | "calendar";

export const SEVERITIES = [
  "info",
  "notice",
  "warning",
  "error",
  "unknown",
] as const;

export type RuleNode = { id: number; invert: boolean } & (
  | { kind: "group"; op: GroupOp; children: RuleNode[] }
  | { kind: "always" }
  | {
      kind: "field";
      match: "exact" | "regex";
      field: string;
      values: string[];
      regex: string;
    }
  | { kind: "severity"; severities: string[] }
  | { kind: "calendar"; schedule: string }
);

/** The node kinds a rule's type select offers, in Proxmox's order. */
export type NodeType =
  | "always"
  | "all-of"
  | "any-of"
  | "one-of"
  | "field"
  | "severity"
  | "calendar";

let nextId = 1;
export function newId(): number {
  return nextId++;
}

export function newNode(type: NodeType, invert = false): RuleNode {
  const base = { id: newId(), invert };
  switch (type) {
    case "always":
      return { ...base, kind: "always" };
    case "all-of":
    case "any-of":
    case "one-of":
      return { ...base, kind: "group", op: type, children: [] };
    case "field":
      return { ...base, kind: "field", match: "exact", field: "", values: [], regex: "" };
    case "severity":
      return { ...base, kind: "severity", severities: [...SEVERITIES] };
    case "calendar":
      return { ...base, kind: "calendar", schedule: "00:00-23:59" };
  }
}

export function typeOf(node: RuleNode): NodeType {
  return node.kind === "group" ? node.op : node.kind;
}

/** A node changed to another type, as Proxmox's Rule Type select does: a group keeps its sub-rules, a leaf starts over. */
export function retype(node: RuleNode, type: NodeType): RuleNode {
  const fresh = newNode(type, false);
  if (node.kind === "group" && fresh.kind === "group") {
    return { ...fresh, id: node.id, children: node.children };
  }
  return { ...fresh, id: node.id };
}

/** Thrown for an expression this editor cannot show; it names why. */
export class ExpressionError extends Error {}

type Json = unknown;

function isRecord(value: Json): value is Record<string, Json> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

function stringList(value: Json, what: string): string[] {
  if (!Array.isArray(value) || value.some((v) => typeof v !== "string")) {
    throw new ExpressionError(`${what} must be a list of strings`);
  }
  return value as string[];
}

function visit(json: Json): RuleNode {
  if (!isRecord(json)) throw new ExpressionError("a rule must be an object");
  const keys = Object.keys(json);
  if (keys.length !== 1) throw new ExpressionError("a rule has exactly one key");
  const key = keys[0] as string;
  const value = json[key];
  switch (key) {
    case "not": {
      const child = visit(value);
      return { ...child, invert: !child.invert };
    }
    case "all-of":
    case "any-of":
    case "one-of": {
      if (!Array.isArray(value)) throw new ExpressionError(`${key} must be a list`);
      return {
        id: newId(),
        invert: false,
        kind: "group",
        op: key,
        children: value.map(visit),
      };
    }
    case "constant":
      if (typeof value !== "boolean") throw new ExpressionError("constant must be a boolean");
      return { id: newId(), kind: "always", invert: !value };
    case "match": {
      if (!isRecord(value)) throw new ExpressionError("match must be an object");
      switch (value["type"]) {
        case "calendar":
          if (typeof value["schedule"] !== "string")
            throw new ExpressionError("a calendar rule needs a schedule");
          return { id: newId(), invert: false, kind: "calendar", schedule: value["schedule"] };
        case "severity":
          return {
            id: newId(),
            invert: false,
            kind: "severity",
            severities: stringList(value["severities"], "severities"),
          };
        case "field": {
          if (typeof value["field"] !== "string")
            throw new ExpressionError("a field rule needs a field");
          const hasRegex = value["regex"] !== undefined;
          const hasValues = value["values"] !== undefined;
          // expression.rs test_field_matcher_ambigious_variant: both is refused.
          if (hasRegex && hasValues)
            throw new ExpressionError("a field rule has either regex or values, not both");
          if (hasRegex && typeof value["regex"] !== "string")
            throw new ExpressionError("regex must be a string");
          return {
            id: newId(),
            invert: false,
            kind: "field",
            match: hasRegex ? "regex" : "exact",
            field: value["field"],
            regex: hasRegex ? (value["regex"] as string) : "",
            values: hasValues ? stringList(value["values"], "values") : [],
          };
        }
      }
      throw new ExpressionError("unknown match type");
    }
  }
  throw new ExpressionError(`unknown rule ${key}`);
}

/** The tree for an expression's JSON text; throws ExpressionError for what the editor cannot show. */
export function parseExpression(text: string): RuleNode {
  let json: Json;
  try {
    json = JSON.parse(text);
  } catch {
    throw new ExpressionError("not valid JSON");
  }
  return visit(json);
}

function toJson(node: RuleNode): Json {
  let out: Json;
  switch (node.kind) {
    case "group":
      out = { [node.op]: node.children.map(toJson) };
      break;
    case "always":
      // Inverted, "Never match": the constant false carries the inversion itself.
      return { constant: !node.invert };
    case "field":
      out = {
        match:
          node.match === "exact"
            ? { type: "field", field: node.field, values: node.values }
            : { type: "field", field: node.field, regex: node.regex },
      };
      break;
    case "severity":
      out = { match: { type: "severity", severities: node.severities } };
      break;
    case "calendar":
      out = { match: { type: "calendar", schedule: node.schedule } };
      break;
  }
  return node.invert ? { not: out } : out;
}

/** The expression's JSON text for a tree. */
export function serializeExpression(node: RuleNode): string {
  return JSON.stringify(toJson(node));
}

export type RuleErrorCode = "severity" | "field" | "calendar" | "group" | "range";

function minutes(time: string): number {
  const [h, m] = time.split(":");
  return Number(h) * 60 + Number(m ?? "0");
}

/**
 * Why a node is incomplete, as Proxmox marks it, or undefined. Only a schedule
 * the editor itself writes has its times compared; any other is left to Proxmox.
 */
export function nodeError(node: RuleNode): RuleErrorCode | undefined {
  switch (node.kind) {
    case "severity":
      return node.severities.length === 0 ? "severity" : undefined;
    case "field": {
      const empty = node.match === "exact" ? node.values.length === 0 : node.regex === "";
      return node.field === "" || empty ? "field" : undefined;
    }
    case "calendar": {
      if (node.schedule.trim() === "") return "calendar";
      const parsed = /^(?:\S*\s+)?([0-9:]+)-([0-9:]+)$/.exec(node.schedule.trim());
      if (parsed && minutes(parsed[1] as string) > minutes(parsed[2] as string)) return "range";
      return undefined;
    }
    case "group":
      return node.children.length === 0 ? "group" : undefined;
    case "always":
      return undefined;
  }
}

/** The distinct problems in a tree, each once. */
export function treeErrors(node: RuleNode): RuleErrorCode[] {
  const found = new Set<RuleErrorCode>();
  const walk = (n: RuleNode) => {
    const e = nodeError(n);
    if (e) found.add(e);
    if (n.kind === "group") n.children.forEach(walk);
  };
  walk(node);
  return [...found];
}

// --- the flat form -----------------------------------------------------------

/** A flat matcher's rules, in the order Proxmox's migrate gives its children: calendars, then fields, then severities. */
export interface FlatRule {
  id: number;
  kind: MatchKind;
  match: "exact" | "regex";
  field: string;
  /** Exact: the values, comma separated; regex: the expression. */
  value: string;
  severities: string[];
  schedule: string;
}

export type FlatMode = "all" | "any";

export interface FlatMatcher {
  mode: FlatMode;
  invert: boolean;
  rules: FlatRule[];
}

export function newFlatRule(kind: MatchKind): FlatRule {
  return {
    id: newId(),
    kind,
    match: "exact",
    field: "",
    value: "",
    severities: kind === "severity" ? [...SEVERITIES] : [],
    schedule: kind === "calendar" ? "00:00-23:59" : "",
  };
}

// The match-field entry Proxmox's editor parses: (regex|exact):<field>=<value>.
const MATCH_FIELD = /^(?:(regex|exact):)?([A-Za-z0-9_][A-Za-z0-9._-]*)=(.+)$/;

/** A matcher's flat options as rules. */
export function flatOf(matcher: {
  mode?: string | undefined;
  "invert-match"?: boolean | undefined;
  "match-field"?: string[] | undefined;
  "match-severity"?: string[] | undefined;
  "match-calendar"?: string[] | undefined;
}): FlatMatcher {
  const rules: FlatRule[] = [];
  for (const schedule of matcher["match-calendar"] ?? []) {
    rules.push({ ...newFlatRule("calendar"), schedule });
  }
  for (const entry of matcher["match-field"] ?? []) {
    const m = MATCH_FIELD.exec(entry);
    rules.push({
      ...newFlatRule("field"),
      match: m?.[1] === "regex" ? "regex" : "exact",
      field: m?.[2] ?? entry,
      value: m?.[3] ?? "",
    });
  }
  for (const entry of matcher["match-severity"] ?? []) {
    rules.push({ ...newFlatRule("severity"), severities: entry.split(",").filter((s) => s !== "") });
  }
  return {
    mode: matcher.mode === "any" ? "any" : "all",
    invert: matcher["invert-match"] === true,
    rules,
  };
}

/** The flat options' three lists. */
export function flatLists(flat: FlatMatcher): {
  "match-field": string[];
  "match-severity": string[];
  "match-calendar": string[];
} {
  const of = (kind: MatchKind) => flat.rules.filter((r) => r.kind === kind);
  return {
    "match-field": of("field").map((r) => `${r.match}:${r.field}=${r.value}`),
    "match-severity": of("severity").map((r) => r.severities.join(",")),
    "match-calendar": of("calendar").map((r) => r.schedule),
  };
}

/** Why a flat rule is incomplete, as Proxmox marks it. */
export function flatRuleError(rule: FlatRule): RuleErrorCode | undefined {
  switch (rule.kind) {
    case "field":
      return rule.field === "" || rule.value === "" ? "field" : undefined;
    case "severity":
      return rule.severities.length === 0 ? "severity" : undefined;
    case "calendar":
      return rule.schedule.trim() === "" ? "calendar" : undefined;
  }
}

/**
 * The expression Proxmox's migrate-to-expression gives a flat matcher
 * (generate_expression_from_legacy_config): constant true with no rules, else
 * all-of or any-of the rules, wrapped in "not" when inverted.
 */
export function flatToTree(flat: FlatMatcher): RuleNode {
  if (flat.rules.length === 0) return newNode("always");
  const children: RuleNode[] = [];
  const kinds: MatchKind[] = ["calendar", "field", "severity"];
  for (const kind of kinds) {
    for (const r of flat.rules.filter((x) => x.kind === kind)) {
      if (kind === "calendar") {
        children.push({ id: newId(), invert: false, kind: "calendar", schedule: r.schedule });
      } else if (kind === "field") {
        children.push({
          id: newId(),
          invert: false,
          kind: "field",
          match: r.match,
          field: r.field,
          values: r.match === "exact" ? r.value.split(",") : [],
          regex: r.match === "regex" ? r.value : "",
        });
      } else {
        children.push({ id: newId(), invert: false, kind: "severity", severities: r.severities });
      }
    }
  }
  return {
    id: newId(),
    invert: flat.invert,
    kind: "group",
    op: flat.mode === "any" ? "any-of" : "all-of",
    children,
  };
}

// --- calendar events ---------------------------------------------------------

export const WEEKDAYS = ["mon", "tue", "wed", "thu", "fri", "sat", "sun"] as const;

/** The schedule Proxmox's calendar builder writes: weekdays (a contiguous run as a..b) and a time range. */
export function buildSchedule(days: readonly string[], start: string, end: string): string {
  const chosen = WEEKDAYS.filter((d) => days.includes(d));
  const range = `${start}-${end}`;
  if (chosen.length === 0 || chosen.length === WEEKDAYS.length) return range;
  const idx = chosen.map((d) => WEEKDAYS.indexOf(d));
  const contiguous = idx.every((n, i) => i === 0 || n === (idx[i - 1] as number) + 1);
  const dayText = contiguous && chosen.length > 1
    ? `${chosen[0] as string}..${chosen[chosen.length - 1] as string}`
    : chosen.join(",");
  return `${dayText} ${range}`;
}

/** The builder's parts for a schedule it could have written, else null. */
export function parseSchedule(
  schedule: string,
): { days: string[]; start: string; end: string } | null {
  const m = /^(?:(\S+)\s+)?(\d\d:\d\d)-(\d\d:\d\d)$/.exec(schedule.trim());
  if (!m) return null;
  const spec = m[1];
  let days: string[] = [...WEEKDAYS];
  if (spec !== undefined) {
    days = [];
    for (const part of spec.split(",")) {
      const run = /^([a-z]{3})\.\.([a-z]{3})$/.exec(part);
      if (run) {
        const a = WEEKDAYS.indexOf(run[1] as (typeof WEEKDAYS)[number]);
        const b = WEEKDAYS.indexOf(run[2] as (typeof WEEKDAYS)[number]);
        if (a < 0 || b < a) return null;
        days.push(...WEEKDAYS.slice(a, b + 1));
      } else if ((WEEKDAYS as readonly string[]).includes(part)) {
        days.push(part);
      } else {
        return null;
      }
    }
  }
  return { days, start: m[2] as string, end: m[3] as string };
}
