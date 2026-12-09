/**
 * The search a list carries: chips over named fields, and plain words that
 * look in every column. A list describes its fields in a schema; the engine
 * (engine.ts, parse.ts, suggest.ts) and the box (components/list-search)
 * know nothing else about it.
 */

/** A set of values (any of them), or a bound on a number. */
export type ListFilter = EnumFilter | NumberFilter;

export interface EnumFilter {
  field: string;
  op: "is" | "not";
  /** As the field shows them; compared without regard to case. */
  values: string[];
}

export interface NumberFilter {
  field: string;
  op: "gt" | "lt";
  value: number;
}

/** What the box holds: its chips, and the text typed after them. */
export interface ListQuery {
  filters: ListFilter[];
  text: string;
}

interface FieldBase {
  /** Typed before a colon (`status:`); lowercase. */
  key: string;
  /** What a chip and the filters panel call it. */
  label: string;
  /** Other words for the key, lowercase: `state` for status, `tags` for tag. */
  words?: readonly string[];
  /**
   * Listed in the filters panel and under Narrow by. False for a field with a
   * value per row, such as a VMID: typed or suggested, not browsed.
   */
  facet?: boolean;
}

export interface EnumField<Row> extends FieldBase {
  kind: "enum";
  /** The values a row holds, as they are shown: "Running", "pve-01". */
  values: (row: Row) => readonly string[];
  /** Words that stand for a value, lowercase: `off` for "Stopped". */
  synonyms?: Readonly<Record<string, string>>;
  /** Lists the values in this order, not by how many rows hold each. */
  order?: readonly string[];
  /**
   * Whether plain words look in its values (the default). False for a Yes/No
   * field: `no` would match nearly every row.
   */
  freeText?: boolean;
  /**
   * A typed value names one value only: `vmid:10` is VMID 10, not every VMID
   * with a 10 in it.
   */
  exact?: boolean;
}

/**
 * percent: 0 to 100. count: a whole number. duration: seconds. age: hours
 * since, as a backup's.
 */
export type NumberUnit = "percent" | "count" | "duration" | "age";

export interface NumberPreset {
  op: "gt" | "lt";
  value: number;
}

export interface NumberField<Row> extends FieldBase {
  kind: "number";
  /** Null when the row has no reading: it then meets no bound. */
  value: (row: Row) => number | null;
  unit: NumberUnit;
  presets: readonly NumberPreset[];
}

export type SearchField<Row> = EnumField<Row> | NumberField<Row>;

export interface ListSearchSchema<Row> {
  fields: readonly SearchField<Row>[];
  /**
   * What plain words look in besides every enum field's values: a name, a
   * VMID, notes.
   */
  text: (row: Row) => readonly (string | number | null | undefined)[];
  /** Keys that mean plain text: `name:web` searches for "web". */
  textKeys?: readonly string[];
  /** Offered on an empty box. */
  hints?: readonly ListFilter[];
}

export function isEnumFilter(filter: ListFilter): filter is EnumFilter {
  return filter.op === "is" || filter.op === "not";
}
