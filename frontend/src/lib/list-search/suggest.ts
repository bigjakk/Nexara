import {
  holdsWords,
  liveSearch,
  matchesFilter,
  offeredFields,
  sameFilter,
  withFilter,
} from "./engine";
import { findField, orderedValues, tallyValues } from "./fields";
import {
  currentTerm,
  flip,
  parseNumberTerm,
  parseTyped,
  type Term,
} from "./parse";
import type {
  EnumFilter,
  ListFilter,
  ListQuery,
  ListSearchSchema,
  NumberField,
  NumberFilter,
  SearchField,
} from "./types";

export type Suggestion<Row> =
  | {
      kind: "filter";
      filter: ListFilter;
      /** Rows shown once it is picked. */
      count: number;
      /** The typed part to mark in the value, lowercase; "" for none. */
      hit: string;
      /** Every value holding what was typed, as one filter. */
      any?: boolean;
    }
  /** A field to narrow by: picking it starts `key:` in the box. */
  | { kind: "field"; field: SearchField<Row>; samples: string[] }
  /** Keep the words as typed, looked for in every column. */
  | { kind: "text"; text: string };

export interface SuggestionGroup<Row> {
  /**
   * hints: offered on an empty box. fields: fields to narrow by. values: a
   * typed word's meanings. field: one field's values or bounds. text: the
   * plain search.
   */
  key: "hints" | "fields" | "values" | "field" | "text";
  /** For "field": whose values they are. */
  field?: SearchField<Row>;
  items: Suggestion<Row>[];
}

export interface Suggestions<Row> {
  term: Term;
  /**
   * A filter is being written and has its value (`node:pv`, `cpu 80`,
   * `-sto`): the first item is what Enter picks. Without a value (`node:`)
   * nothing is picked until an item is chosen.
   */
  defaultFirst: boolean;
  groups: SuggestionGroup<Row>[];
}

/** Values offered for a typed value, at most. */
const VALUE_LIMIT = 6;
/** Candidates counted for a typed value, at most: each count reads the rows. */
const CANDIDATE_LIMIT = 40;
/** One field's values listed, at most. */
const FIELD_VALUE_LIMIT = 30;

/** A stable name for an item, for the box to keep the same one highlighted. */
export function suggestionKey<Row>(item: Suggestion<Row>): string {
  if (item.kind === "filter") {
    return `f:${JSON.stringify(item.filter)}${item.any === true ? ":any" : ""}`;
  }
  return item.kind === "field" ? `k:${item.field.key}` : "t";
}

function numberItems<Row extends object>(
  field: NumberField<Row>,
  op: "gt" | "lt" | undefined,
  value: number | undefined,
  negated: boolean,
): NumberFilter[] {
  const turn = (o: "gt" | "lt") => (negated ? flip(o) : o);
  if (value === undefined) {
    return field.presets
      .filter((p) => op === undefined || p.op === op)
      .map((p) => ({ field: field.key, op: turn(p.op), value: p.value }));
  }
  const ops: ("gt" | "lt")[] = op === undefined ? ["gt", "lt"] : [op];
  return ops.map((o) => ({ field: field.key, op: turn(o), value }));
}

/**
 * What the box offers for the term being typed:
 * - nothing typed: the list's hints, and the fields to narrow by;
 * - `node:pv`: the field's values holding "pv";
 * - `cpu 80`: above or below 80%; `cpu` alone: its presets;
 * - a bare value: the fields holding it, best match first, then fields named
 *   like it, then the plain search.
 * A leading `-` or `!` offers each value as "is not", and turns a bound round.
 */
export function suggest<Row extends object>(
  schema: ListSearchSchema<Row>,
  rows: readonly Row[],
  query: ListQuery,
): Suggestions<Row> {
  const term = currentTerm(schema, query.text);
  const rest: ListQuery = {
    filters: query.filters,
    text: query.text.slice(0, term.start),
  };
  // What the rest of the box leaves, once per field: a count is then a pass
  // over those rows with the field's own filters, not a whole search.
  const live = liveSearch(schema, rows, rest);
  const bases = new Map<string, Row[]>();
  const baseFor = (field: string) => {
    let base = bases.get(field);
    if (base === undefined) {
      const others = live.filters.filter((f) => f.field !== field);
      base = rows.filter(
        (row) =>
          others.every((f) => matchesFilter(schema, row, f)) &&
          holdsWords(schema, row, live.words, live.excludes),
      );
      bases.set(field, base);
    }
    return base;
  };
  const count = (filter: ListFilter) => {
    const own = withFilter(
      live.filters.filter((f) => f.field === filter.field),
      filter,
    );
    return baseFor(filter.field).filter((row) =>
      own.every((f) => matchesFilter(schema, row, f)),
    ).length;
  };
  const filterItem = (filter: ListFilter, hit = ""): Suggestion<Row> => ({
    kind: "filter",
    filter,
    count: count(filter),
    hit,
  });
  const offered = offeredFields(schema, rows, query.filters);
  const groups: SuggestionGroup<Row>[] = [];
  const push = (group: SuggestionGroup<Row>) => {
    if (group.items.length > 0) groups.push(group);
  };
  const samples = (field: SearchField<Row>) =>
    field.kind === "enum"
      ? orderedValues(field, tallyValues(field, rows)).slice(0, 3)
      : [];
  const typed = term.text.trim();

  if (typed === "") {
    push({
      key: "hints",
      items: (schema.hints ?? [])
        .filter(
          (hint) =>
            offered.some((f) => f.key === hint.field) &&
            !query.filters.some((f) => sameFilter(f, hint)),
        )
        .map((hint) => filterItem(hint))
        .filter((item) => item.kind === "filter" && item.count > 0),
    });
    push({
      key: "fields",
      items: offered
        .filter((field) => field.facet !== false)
        .map((field) => ({
          kind: "field" as const,
          field,
          samples: samples(field),
        })),
    });
    return { term, defaultFirst: false, groups };
  }

  const negated = /^[-!]./.test(typed);
  const body = negated ? typed.slice(1) : typed;
  const op = negated ? "not" : "is";

  const number = parseNumberTerm(schema, typed);
  if (number !== null) {
    push({
      key: "field",
      field: number.field,
      items: numberItems(number.field, number.op, number.value, negated).map(
        (filter) => filterItem(filter),
      ),
    });
    return { term, defaultFirst: number.value !== undefined, groups };
  }

  const kv = /^([a-z][\w-]*):(.*)$/i.exec(body);
  const kvField = kv?.[1] !== undefined ? findField(schema, kv[1]) : undefined;
  if (kv?.[2] !== undefined && kvField?.kind === "enum") {
    const part = kv[2].replace(/^"|"$/g, "").toLowerCase();
    const tally = tallyValues(kvField, rows);
    const synonym = kvField.synonyms?.[part]?.toLowerCase();
    const isExact = (value: string) =>
      value.toLowerCase() === part || value.toLowerCase() === synonym;
    const holding = orderedValues(kvField, tally).filter(
      (value) => value.toLowerCase().includes(part) || isExact(value),
    );
    // An exact match first, then the rest as listed.
    const listed = [
      ...holding.filter(isExact),
      ...holding.filter((v) => !isExact(v)),
    ].slice(0, FIELD_VALUE_LIMIT);
    const items = listed.map((value) =>
      filterItem({ field: kvField.key, op, values: [value] }, part),
    );
    if (
      part !== "" &&
      holding.length >= 2 &&
      !holding.some(isExact) &&
      kvField.exact !== true
    ) {
      const filter: EnumFilter = { field: kvField.key, op, values: holding };
      items.unshift({
        kind: "filter",
        filter,
        count: count(filter),
        hit: "",
        any: true,
      });
    }
    push({ key: "field", field: kvField, items });
    return { term, defaultFirst: part !== "", groups };
  }
  if (kv?.[1] !== undefined && kvField?.kind === "number") {
    push({
      key: "field",
      field: kvField,
      items: numberItems(kvField, undefined, undefined, negated).map((filter) =>
        filterItem(filter),
      ),
    });
    return { term, defaultFirst: false, groups };
  }

  // A bare value: which fields hold it. A `name:` word, or an unknown key's,
  // is plain text only.
  const word = kv === null ? body.toLowerCase() : "";
  if (word !== "") {
    const scored: {
      field: SearchField<Row>;
      value: string;
      score: number;
      rows: number;
    }[] = [];
    for (const field of offered) {
      if (field.kind !== "enum") continue;
      const synonym = field.synonyms?.[word]?.toLowerCase();
      for (const entry of tallyValues(field, rows).values()) {
        const value = entry.value.toLowerCase();
        const score =
          value === word || value === synonym
            ? 3
            : value.startsWith(word)
              ? 2
              : value.includes(word)
                ? 1
                : 0;
        if (score > 0) {
          scored.push({ field, value: entry.value, score, rows: entry.rows });
        }
      }
    }
    scored.sort((a, b) => b.score - a.score || b.rows - a.rows);
    const items: Suggestion<Row>[] = [];
    for (const candidate of scored.slice(0, CANDIDATE_LIMIT)) {
      if (items.length >= VALUE_LIMIT) break;
      const filter: EnumFilter = {
        field: candidate.field.key,
        op,
        values: [candidate.value],
      };
      if (query.filters.some((f) => sameFilter(f, filter))) continue;
      const item = filterItem(
        filter,
        candidate.value.toLowerCase().includes(word) ? word : "",
      );
      if (item.kind === "filter" && item.count > 0) items.push(item);
    }
    push({ key: "values", items });
    if (!negated && word.length >= 2) {
      push({
        key: "fields",
        items: offered
          .filter((field) =>
            [field.key, field.label.toLowerCase(), ...(field.words ?? [])].some(
              (name) => name.startsWith(word),
            ),
          )
          .slice(0, 2)
          .map((field) => ({
            kind: "field" as const,
            field,
            samples: samples(field),
          })),
      });
    }
  }
  if (!negated) {
    // Enter keeps the words; what is typed in the syntax becomes chips.
    const words = parseTyped(schema, rows, query.text).text.trim();
    if (words !== "")
      push({ key: "text", items: [{ kind: "text", text: words }] });
  }
  // A `-word` is a word to leave out, as Enter keeps it; its "is not" items
  // are there to pick.
  return { term, defaultFirst: false, groups };
}
