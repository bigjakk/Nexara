import {
  flatLists,
  flatOf,
  flatRuleError,
  flatToTree,
  newNode,
  parseExpression,
  serializeExpression,
  treeErrors,
  type FlatMatcher,
  type RuleErrorCode,
  type RuleNode,
} from "./match-expression";

/**
 * A matcher's editor as Proxmox's NotificationMatcherEdit draws it: General
 * (name, enable, comment), Match Rules (the flat options, or the expression's
 * tree when every node has expressions) and Targets to Notify.
 */

/** A matcher as the single read answers it (api/notify-queries NotifyMatcher). */
export interface MatcherRead {
  comment?: string | undefined;
  disable?: boolean | undefined;
  "invert-match"?: boolean | undefined;
  mode?: string | undefined;
  "match-field"?: string[] | undefined;
  "match-severity"?: string[] | undefined;
  "match-calendar"?: string[] | undefined;
  target?: string[] | undefined;
  expression?: string | undefined;
}

export type MatcherRules =
  | { shape: "flat"; flat: FlatMatcher }
  | { shape: "tree"; tree: RuleNode };

export interface MatcherValues {
  enable: boolean;
  comment: string;
  targets: string[];
  rules: MatcherRules;
}

export function newMatcherValues(expressions: boolean): MatcherValues {
  return {
    enable: true,
    comment: "",
    targets: [],
    rules: expressions
      ? { shape: "tree", tree: newNode("always") }
      : { shape: "flat", flat: { mode: "all", invert: false, rules: [] } },
  };
}

/**
 * The form's values for a read matcher. With expressions offered the read was
 * asked to migrate, so a flat matcher arrives as an expression; one that still
 * arrives flat (an older answer) is migrated here by the same rule. Throws
 * ExpressionError for an expression the tree cannot show.
 */
export function matcherValuesOf(read: MatcherRead, expressions: boolean): MatcherValues {
  const base = {
    enable: read.disable !== true,
    comment: read.comment ?? "",
    targets: read.target ?? [],
  };
  if (!expressions) {
    return { ...base, rules: { shape: "flat", flat: flatOf(read) } };
  }
  const tree =
    read.expression !== undefined && read.expression !== ""
      ? parseExpression(read.expression)
      : flatToTree(flatOf(read));
  return { ...base, rules: { shape: "tree", tree } };
}

export type MatcherErrorCode = "name" | "targets" | RuleErrorCode;

/** Proxmox's own checks: a name, at least one target, every rule complete. */
export function checkMatcherValues(
  isCreate: boolean,
  name: string,
  v: MatcherValues,
): MatcherErrorCode[] {
  const found: MatcherErrorCode[] = [];
  if (isCreate && (name.length < 2 || name.length > 32 || !/^[A-Za-z0-9_][A-Za-z0-9._-]*$/.test(name))) {
    found.push("name");
  }
  if (v.targets.length === 0) found.push("targets");
  if (v.rules.shape === "tree") {
    found.push(...treeErrors(v.rules.tree));
  } else {
    for (const rule of v.rules.flat.rules) {
      const e = flatRuleError(rule);
      if (e && !found.includes(e)) found.push(e);
    }
  }
  return found;
}

const FLAT_KEYS = ["match-field", "match-severity", "match-calendar", "mode", "invert-match"];

function sameList(a: string[], b: string[]): boolean {
  return a.length === b.length && a.every((x, i) => x === b[i]);
}

/** What a create sends: only the keys that are set. */
export function matcherCreateBody(name: string, v: MatcherValues): Record<string, unknown> {
  const body: Record<string, unknown> = { name, target: v.targets };
  if (v.comment.trim() !== "") body["comment"] = v.comment.trim();
  if (!v.enable) body["disable"] = true;
  if (v.rules.shape === "tree") {
    body["expression"] = serializeExpression(v.rules.tree);
  } else {
    const { flat } = v.rules;
    if (flat.mode === "any") body["mode"] = "any";
    if (flat.invert) body["invert-match"] = true;
    for (const [key, list] of Object.entries(flatLists(flat))) {
      if (list.length > 0) body[key] = list;
    }
  }
  return body;
}

/**
 * What an update sends: what changed from `opened`, `delete` for what was
 * cleared, and the digest. Changed rules of an expression send the expression
 * and delete every flat option, as Proxmox's editor does (the two are
 * exclusive). An empty body means nothing changed.
 */
export function matcherUpdateBody(
  opened: MatcherValues,
  v: MatcherValues,
  digest: string,
): Record<string, unknown> {
  const body: Record<string, unknown> = {};
  const cleared: string[] = [];
  if (v.comment.trim() !== opened.comment.trim()) {
    if (v.comment.trim() === "") cleared.push("comment");
    else body["comment"] = v.comment.trim();
  }
  if (v.enable !== opened.enable) {
    if (v.enable) cleared.push("disable");
    else body["disable"] = true;
  }
  // The same targets in another order are no change.
  if (!sameList([...v.targets].sort(), [...opened.targets].sort()))
    body["target"] = v.targets;
  if (v.rules.shape === "tree" && opened.rules.shape === "tree") {
    const now = serializeExpression(v.rules.tree);
    if (now !== serializeExpression(opened.rules.tree)) {
      body["expression"] = now;
      cleared.push(...FLAT_KEYS);
    }
  } else if (v.rules.shape === "flat" && opened.rules.shape === "flat") {
    const was = opened.rules.flat;
    const flat = v.rules.flat;
    const before = flatLists(was);
    for (const [key, list] of Object.entries(flatLists(flat))) {
      const prior = before[key as keyof typeof before];
      if (sameList(list, prior)) continue;
      if (list.length === 0) cleared.push(key);
      else body[key] = list;
    }
    if (flat.mode !== was.mode) body["mode"] = flat.mode;
    if (flat.invert !== was.invert) {
      if (flat.invert) body["invert-match"] = true;
      else cleared.push("invert-match");
    }
  }
  if (cleared.length > 0) body["delete"] = cleared;
  if (Object.keys(body).length > 0) body["digest"] = digest;
  return body;
}
