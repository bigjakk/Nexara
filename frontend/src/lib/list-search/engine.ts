import {
  fieldByKey,
  orderedValues,
  synonymsByValue,
  tallyValues,
} from "./fields";
import { parseTyped, readText, settledText } from "./parse";
import {
  isEnumFilter,
  type EnumField,
  type EnumFilter,
  type ListFilter,
  type ListQuery,
  type ListSearchSchema,
  type SearchField,
} from "./types";

export const EMPTY_QUERY: ListQuery = { filters: [], text: "" };

/** Whether the box holds anything that narrows the list. */
export function isSearching<Row>(
  schema: ListSearchSchema<Row>,
  query: ListQuery,
): boolean {
  if (query.filters.length > 0) return true;
  const typed = readText(schema, settledText(schema, query.text));
  return (
    typed.words.length > 0 || typed.excludes.length > 0 || typed.filters > 0
  );
}

/** What the box applies now: its chips, the filters typed in full, its words. */
export interface LiveSearch {
  filters: ListFilter[];
  words: string[];
  excludes: string[];
}

/**
 * The search as it applies while it is typed: the chips, every filter typed
 * in full in the search syntax (`-tag:prod web` hides the prod rows before
 * Enter makes it a chip), and the plain words. A filter still being written
 * at the end waits.
 */
export function liveSearch<Row>(
  schema: ListSearchSchema<Row>,
  rows: readonly Row[],
  query: ListQuery,
): LiveSearch {
  const typed = parseTyped(schema, rows, settledText(schema, query.text));
  const { words, excludes } = readText(schema, typed.text);
  // Joined as Enter will join them, so the list does not change when it does.
  return {
    filters: typed.filters.reduce(withFilter, [...query.filters]),
    words,
    excludes,
  };
}

// Each filter's values in lowercase, made once per filter object.
const lowered = new WeakMap<object, ReadonlySet<string>>();

function enumHolds<Row>(field: EnumField<Row>, row: Row, filter: EnumFilter) {
  let values = lowered.get(filter);
  if (values === undefined) {
    values = new Set(filter.values.map((v) => v.toLowerCase()));
    lowered.set(filter, values);
  }
  const wanted = values;
  return field.values(row).some((v) => wanted.has(v.toLowerCase()));
}

/** Whether a row meets one filter. A filter on a field the list lacks meets every row. */
export function matchesFilter<Row>(
  schema: ListSearchSchema<Row>,
  row: Row,
  filter: ListFilter,
): boolean {
  const field = fieldByKey(schema, filter.field);
  if (field === undefined) return true;
  if (isEnumFilter(filter)) {
    if (field.kind !== "enum") return true;
    const holds = enumHolds(field, row, filter);
    return filter.op === "is" ? holds : !holds;
  }
  if (field.kind !== "number") return true;
  const value = field.value(row);
  if (value === null || Number.isNaN(value)) return false;
  return filter.op === "gt" ? value > filter.value : value < filter.value;
}

// What plain words are looked for in, per row: built once for each row object.
const haystacks = new WeakMap<object, WeakMap<object, string>>();

function haystack<Row extends object>(
  schema: ListSearchSchema<Row>,
  row: Row,
): string {
  let bySchema = haystacks.get(schema);
  if (bySchema === undefined) {
    bySchema = new WeakMap();
    haystacks.set(schema, bySchema);
  }
  const cached = bySchema.get(row);
  if (cached !== undefined) return cached;
  const parts: string[] = [];
  for (const part of schema.text(row)) {
    if (part !== null && part !== undefined && part !== "") {
      parts.push(String(part));
    }
  }
  for (const field of schema.fields) {
    if (field.kind !== "enum" || field.freeText === false) continue;
    const synonyms = synonymsByValue(field);
    for (const value of field.values(row)) {
      parts.push(value, ...(synonyms.get(value.toLowerCase()) ?? []));
    }
  }
  // A line apiece, so that one word cannot run from one value into the next.
  const text = parts.join("\n").toLowerCase();
  bySchema.set(row, text);
  return text;
}

/**
 * Whether a row holds every word, each anywhere in its searchable columns,
 * and none of the excluded ones.
 */
export function holdsWords<Row extends object>(
  schema: ListSearchSchema<Row>,
  row: Row,
  words: readonly string[],
  excludes: readonly string[] = [],
): boolean {
  if (words.length === 0 && excludes.length === 0) return true;
  const text = haystack(schema, row);
  return (
    words.every((word) => text.includes(word)) &&
    !excludes.some((word) => text.includes(word))
  );
}

/**
 * The rows the box leaves: every filter met (filters on `skipField` aside),
 * typed ones included, every plain word held and no excluded one.
 */
export function filterRows<Row extends object>(
  schema: ListSearchSchema<Row>,
  rows: readonly Row[],
  query: ListQuery,
  skipField?: string,
): Row[] {
  const live = liveSearch(schema, rows, query);
  const filters = live.filters.filter((f) => f.field !== skipField);
  return rows.filter(
    (row) =>
      filters.every((filter) => matchesFilter(schema, row, filter)) &&
      holdsWords(schema, row, live.words, live.excludes),
  );
}

function sameValues(a: readonly string[], b: readonly string[]): boolean {
  if (a.length !== b.length) return false;
  const lower = new Set(a.map((v) => v.toLowerCase()));
  return b.every((v) => lower.has(v.toLowerCase()));
}

/** Whether two filters say the same thing. */
export function sameFilter(a: ListFilter, b: ListFilter): boolean {
  if (a.field !== b.field || a.op !== b.op) return false;
  if (isEnumFilter(a) || isEnumFilter(b)) {
    return isEnumFilter(a) && isEnumFilter(b) && sameValues(a.values, b.values);
  }
  return a.value === b.value;
}

/**
 * The filters with one more: values join a filter of the same field and op
 * ("Node is pve-01 or pve-02"); a bound replaces the field's bound the same
 * way, so a range keeps its other end.
 */
export function withFilter(
  filters: readonly ListFilter[],
  next: ListFilter,
): ListFilter[] {
  const at = filters.findIndex(
    (f) => f.field === next.field && f.op === next.op,
  );
  if (at < 0) return [...filters, next];
  const current = filters[at];
  if (current === undefined) return [...filters, next];
  let merged: ListFilter = next;
  if (isEnumFilter(current) && isEnumFilter(next)) {
    const values = [...current.values];
    for (const value of next.values) {
      if (!values.some((v) => v.toLowerCase() === value.toLowerCase())) {
        values.push(value);
      }
    }
    merged = { ...current, values };
  }
  return filters.map((f, i) => (i === at ? merged : f));
}

/** The filters with every one on `field` replaced by `next`, or removed. */
export function setFieldFilter(
  filters: readonly ListFilter[],
  field: string,
  next: ListFilter | null,
): ListFilter[] {
  const kept = filters.filter((f) => f.field !== field);
  return next === null ? kept : [...kept, next];
}

/** The filters with the one at `index` replaced by `next`, or removed. */
export function replaceFilter(
  filters: readonly ListFilter[],
  index: number,
  next: ListFilter | null,
): ListFilter[] {
  return filters.flatMap((f, i) => (i !== index ? [f] : next ? [next] : []));
}

/**
 * Ticks or unticks one value of an enum field. With `index`, in that filter;
 * without, in the field's first filter, made when there is none. A filter left
 * with no value goes.
 */
export function toggleValue(
  filters: readonly ListFilter[],
  field: string,
  value: string,
  index?: number,
): ListFilter[] {
  const at =
    index ?? filters.findIndex((f) => f.field === field && isEnumFilter(f));
  const current = at >= 0 ? filters[at] : undefined;
  if (current === undefined || !isEnumFilter(current)) {
    return [...filters, { field, op: "is", values: [value] }];
  }
  const lower = value.toLowerCase();
  const values = current.values.some((v) => v.toLowerCase() === lower)
    ? current.values.filter((v) => v.toLowerCase() !== lower)
    : [...current.values, value];
  return replaceFilter(
    filters,
    at,
    values.length > 0 ? { ...current, values } : null,
  );
}

export interface ValueCount {
  value: string;
  /** Rows shown were it ticked, with every other field's filters kept. */
  count: number;
}

/**
 * Every value the rows hold for an enum field, with how many rows each would
 * show beside the other fields' filters and the plain words: what a ticked
 * value adds, whatever is ticked in the field already.
 */
export function valueCounts<Row extends object>(
  schema: ListSearchSchema<Row>,
  rows: readonly Row[],
  query: ListQuery,
  field: EnumField<Row>,
): ValueCount[] {
  const base = filterRows(schema, rows, query, field.key);
  const counts = tallyValues(field, base);
  return orderedValues(field, tallyValues(field, rows)).map((value) => ({
    value,
    count: counts.get(value.toLowerCase())?.rows ?? 0,
  }));
}

/** The filters with the one at `at` replaced, and no other of its field and op left. */
export function putFilter(
  filters: readonly ListFilter[],
  at: number,
  next: ListFilter,
): ListFilter[] {
  return filters.flatMap((f, i) =>
    i === at ? [next] : f.field === next.field && f.op === next.op ? [] : [f],
  );
}

/**
 * How many rows a filter would show once it is set the way the editor sets it:
 * in place of the filter at `at`, or joined to the others when `at` is below
 * zero. The field's other bound, which the filter leaves in place, still counts.
 */
export function countWith<Row extends object>(
  schema: ListSearchSchema<Row>,
  rows: readonly Row[],
  query: ListQuery,
  filter: ListFilter,
  at = -1,
): number {
  const filters =
    at >= 0
      ? putFilter(query.filters, at, filter)
      : withFilter(query.filters, filter);
  return filterRows(schema, rows, { ...query, filters }).length;
}

export type Relaxation =
  | { kind: "filter"; index: number; count: number }
  | { kind: "text"; count: number };

/**
 * What to drop when nothing matches: each filter, and the plain words, that
 * would bring rows back on its own, with how many.
 */
export function relaxations<Row extends object>(
  schema: ListSearchSchema<Row>,
  rows: readonly Row[],
  query: ListQuery,
): Relaxation[] {
  const out: Relaxation[] = [];
  query.filters.forEach((_, index) => {
    const count = filterRows(schema, rows, {
      ...query,
      filters: replaceFilter(query.filters, index, null),
    }).length;
    if (count > 0) out.push({ kind: "filter", index, count });
  });
  if (query.text.trim() !== "") {
    const count = filterRows(schema, rows, { ...query, text: "" }).length;
    if (count > 0) out.push({ kind: "text", count });
  }
  return out;
}

/**
 * The fields worth offering for these rows: an enum field whose values split
 * them (two values, or one that some rows lack), a number field some row has a
 * reading of, and any field a filter is on.
 */
export function offeredFields<Row>(
  schema: ListSearchSchema<Row>,
  rows: readonly Row[],
  filters: readonly ListFilter[] = [],
): SearchField<Row>[] {
  return schema.fields.filter((field) => {
    if (filters.some((f) => f.field === field.key)) return true;
    if (field.kind === "number") {
      return rows.some((row) => field.value(row) !== null);
    }
    const tally = tallyValues(field, rows);
    if (tally.size >= 2) return true;
    const [only] = tally.values();
    return only !== undefined && only.rows < rows.length;
  });
}
