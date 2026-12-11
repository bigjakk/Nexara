import type { EnumField, ListSearchSchema, SearchField } from "./types";

/** The field with this key. */
export function fieldByKey<Row>(
  schema: ListSearchSchema<Row>,
  key: string,
): SearchField<Row> | undefined {
  return schema.fields.find((field) => field.key === key);
}

/** The field a typed word names: its key, another word for it, or its label. */
export function findField<Row>(
  schema: ListSearchSchema<Row>,
  word: string,
): SearchField<Row> | undefined {
  const typed = word.toLowerCase();
  return schema.fields.find(
    (field) =>
      field.key === typed ||
      (field.words ?? []).includes(typed) ||
      field.label.toLowerCase() === typed,
  );
}

/** A key that means plain text, as `name:` does. */
export function isTextKey<Row>(
  schema: ListSearchSchema<Row>,
  word: string,
): boolean {
  return (schema.textKeys ?? []).includes(word.toLowerCase());
}

export interface ValueTally {
  /** The spelling the first row holding it used. */
  value: string;
  /** How many rows hold it. */
  rows: number;
}

/** Every value the rows hold for a field, once each, keyed in lowercase. */
export function tallyValues<Row>(
  field: EnumField<Row>,
  rows: readonly Row[],
): Map<string, ValueTally> {
  const tally = new Map<string, ValueTally>();
  for (const row of rows) {
    const seen = new Set<string>();
    for (const value of field.values(row)) {
      if (value === "") continue;
      const key = value.toLowerCase();
      if (seen.has(key)) continue;
      seen.add(key);
      const entry = tally.get(key);
      if (entry === undefined) tally.set(key, { value, rows: 1 });
      else entry.rows++;
    }
  }
  return tally;
}

/**
 * A field's values as lists show them: in the field's own order when it has
 * one (values it does not name follow), else most rows first, then by name.
 */
export function orderedValues<Row>(
  field: EnumField<Row>,
  tally: ReadonlyMap<string, ValueTally>,
): string[] {
  const entries = [...tally.values()];
  const rank = new Map(
    (field.order ?? []).map((value, i) => [value.toLowerCase(), i]),
  );
  return entries
    .sort((a, b) => {
      const ra = rank.get(a.value.toLowerCase()) ?? Infinity;
      const rb = rank.get(b.value.toLowerCase()) ?? Infinity;
      if (ra !== rb) return ra - rb;
      if (rank.size === 0 && a.rows !== b.rows) return b.rows - a.rows;
      return a.value.localeCompare(b.value, undefined, { numeric: true });
    })
    .map((entry) => entry.value);
}

/**
 * The value a typed word stands for, spelled as the rows spell it: a value
 * typed in another case, else a synonym's value (`zfs` is the ZFS value before
 * it is any synonym's), else a value the field's order names. Undefined when it names none.
 */
export function resolveValue<Row>(
  field: EnumField<Row>,
  tally: ReadonlyMap<string, ValueTally>,
  typed: string,
): string | undefined {
  const word = typed.toLowerCase();
  const held = tally.get(word);
  if (held !== undefined) return held.value;
  const synonym = field.synonyms?.[word];
  if (synonym !== undefined) {
    return tally.get(synonym.toLowerCase())?.value ?? synonym;
  }
  // A value no row holds, but the field names: spelled as the field spells it.
  return field.order?.find((v) => v.toLowerCase() === word);
}

const byValueCache = new WeakMap<object, Map<string, string[]>>();

/** The words that stand for each value of a field, by the value in lowercase. */
export function synonymsByValue<Row>(
  field: EnumField<Row>,
): Map<string, string[]> {
  const cached = byValueCache.get(field);
  if (cached !== undefined) return cached;
  const byValue = new Map<string, string[]>();
  byValueCache.set(field, byValue);
  for (const [word, value] of Object.entries(field.synonyms ?? {})) {
    const key = value.toLowerCase();
    const words = byValue.get(key);
    if (words === undefined) byValue.set(key, [word]);
    else words.push(word);
  }
  return byValue;
}
