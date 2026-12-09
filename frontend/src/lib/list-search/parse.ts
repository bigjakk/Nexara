import {
  findField,
  isTextKey,
  orderedValues,
  resolveValue,
  tallyValues,
} from "./fields";
import type {
  ListFilter,
  ListSearchSchema,
  NumberField,
  NumberUnit,
} from "./types";

/** One word of the box, or a quoted value kept whole, and where it sits. */
interface Piece {
  text: string;
  start: number;
  end: number;
}

function pieces(text: string): Piece[] {
  return [...text.matchAll(/[^\s"]*"[^"]*"[^\s"]*|\S+/g)].map((m) => ({
    text: m[0],
    start: m.index,
    end: m.index + m[0].length,
  }));
}

function stripQuotes(s: string): string {
  return s.length >= 2 && s.startsWith('"') && s.endsWith('"')
    ? s.slice(1, -1)
    : s;
}

const NEGATED = /^[-!]./;
const KEY_VALUE = /^([a-z][\w-]*):(.*)$/i;
/**
 * A number field's word and the bound typed so far, its spaces made single:
 * `cpu`, `cpu 80`, `cpu > 80`, `cpu above 80%`, `uptime>2d`, `-cpu 80`. Single
 * optional spaces keep it from backtracking over a long run of them.
 */
const NUMBER_TERM =
  /^([-!]?)([a-z]+) ?(>|<|above|below|over|under)? ?(?:(\d+(?:\.\d+)?) ?(%|s|m|h|d|w)?)?$/i;

/** Seconds (duration) or hours (age) in one of each unit letter. */
const UNIT_SCALE: Record<"duration" | "age", Record<string, number>> = {
  duration: { s: 1, m: 60, h: 3600, d: 86400, w: 604800 },
  age: { s: 1 / 3600, m: 1 / 60, h: 1, d: 24, w: 168 },
};

function scaled(unit: NumberUnit, value: number, letter: string): number {
  if (unit !== "duration" && unit !== "age") {
    return unit === "percent" ? Math.min(100, value) : value;
  }
  return value * (UNIT_SCALE[unit][letter.toLowerCase()] ?? 1);
}

export const flip = (op: "gt" | "lt") => (op === "gt" ? "lt" : "gt");

export interface NumberTerm<Row> {
  negated: boolean;
  field: NumberField<Row>;
  op: "gt" | "lt" | undefined;
  /** In the field's unit, unit letters applied; undefined until typed. */
  value: number | undefined;
}

/** A number field's word, with the bound typed so far: `cpu`, `cpu > 80`. */
export function parseNumberTerm<Row>(
  schema: ListSearchSchema<Row>,
  term: string,
): NumberTerm<Row> | null {
  const m = NUMBER_TERM.exec(term.trim().replace(/\s+/g, " "));
  if (m?.[2] === undefined) return null;
  const field = findField(schema, m[2]);
  if (field?.kind !== "number") return null;
  const sign = m[3]?.toLowerCase();
  return {
    negated: m[1] !== "",
    field,
    op:
      sign === undefined
        ? undefined
        : sign === "<" || sign === "below" || sign === "under"
          ? "lt"
          : "gt",
    value:
      m[4] === undefined
        ? undefined
        : scaled(field.unit, Number(m[4]), m[5] ?? ""),
  };
}

/**
 * The box's pieces, with a number field's bound joined into one when it was
 * typed with spaces: `cpu > 80 web` is `cpu > 80`, then `web`.
 */
function segments<Row>(schema: ListSearchSchema<Row>, text: string): Piece[] {
  const all = pieces(text);
  const out: Piece[] = [];
  for (let i = 0; i < all.length; i++) {
    let segment = all[i];
    if (segment === undefined) continue;
    if (parseNumberTerm(schema, segment.text) !== null) {
      // An operator, a number and a unit may follow as pieces of their own.
      for (let j = i + 1; j < all.length && j <= i + 3; j++) {
        const next = all[j];
        if (next === undefined) break;
        const joined = text.slice(segment.start, next.end);
        if (parseNumberTerm(schema, joined) === null) break;
        segment = { text: joined, start: segment.start, end: next.end };
        i = j;
      }
    }
    out.push(segment);
  }
  return out;
}

/**
 * What a piece of the box is: a word every row shown must hold, a word none
 * may hold (`-web`), or a filter (`node:pve-01`, `cpu>80`), complete or still
 * missing its value.
 */
type Reading =
  | { kind: "word"; word: string }
  | { kind: "exclude"; word: string }
  | { kind: "filter"; complete: boolean };

function read<Row>(schema: ListSearchSchema<Row>, piece: string): Reading {
  const negated = NEGATED.test(piece);
  const body = negated ? piece.slice(1) : piece;
  const number = parseNumberTerm(schema, piece);
  if (number !== null) {
    // A number field's word alone, with nothing after it, is a word.
    return number.value !== undefined || number.op !== undefined
      ? { kind: "filter", complete: number.value !== undefined }
      : { kind: negated ? "exclude" : "word", word: body.toLowerCase() };
  }
  const kv = KEY_VALUE.exec(body);
  if (kv?.[1] !== undefined && kv[2] !== undefined) {
    const value = stripQuotes(kv[2]).toLowerCase();
    if (isTextKey(schema, kv[1])) {
      return value === ""
        ? { kind: "filter", complete: false }
        : { kind: negated ? "exclude" : "word", word: value };
    }
    if (findField(schema, kv[1]) !== undefined) {
      return { kind: "filter", complete: value !== "" };
    }
  }
  const word = stripQuotes(body).toLowerCase();
  if (word === "") return { kind: "filter", complete: false };
  return { kind: negated ? "exclude" : "word", word };
}

/** The part of the box being typed, which the suggestions are for. */
export interface Term {
  /** Where it starts in the box's text. */
  start: number;
  text: string;
}

/**
 * The last piece of the box, or the number field's bound at its end (`cpu >
 * 80`). Empty after a trailing space, a new word starting, unless a bound
 * still lacks its number (`cpu `).
 */
export function currentTerm<Row>(
  schema: ListSearchSchema<Row>,
  text: string,
): Term {
  const last = segments(schema, text).at(-1);
  if (last === undefined) return { start: text.length, text: "" };
  const number = parseNumberTerm(schema, last.text);
  if (number !== null && number.value === undefined) {
    return { start: last.start, text: text.slice(last.start) };
  }
  if (/\s$/.test(text)) return { start: text.length, text: "" };
  return { start: last.start, text: text.slice(last.start) };
}

/**
 * Whether the term is a filter being written (`node:`, `cpu 8`, `-sto`),
 * which waits until it is complete (a space after it, Enter, a pick) rather
 * than narrowing the list letter by letter.
 */
export function isExpressionTerm<Row>(
  schema: ListSearchSchema<Row>,
  term: string,
): boolean {
  const text = term.trim();
  if (text === "") return false;
  if (parseNumberTerm(schema, text) !== null || NEGATED.test(text)) return true;
  return read(schema, text).kind === "filter";
}

/** The box less a filter still being written at its end. */
export function settledText<Row>(
  schema: ListSearchSchema<Row>,
  text: string,
): string {
  const term = currentTerm(schema, text);
  return isExpressionTerm(schema, term.text) ? text.slice(0, term.start) : text;
}

export interface TextReading {
  /** Words every row shown must hold somewhere, lowercase. */
  words: string[];
  /** Words no row shown may hold (`-web`), lowercase. */
  excludes: string[];
  /** Filters typed in full (`node:pve-01`, `cpu>80`). */
  filters: number;
}

/** What each piece of a text is, as it stands. */
export function readText<Row>(
  schema: ListSearchSchema<Row>,
  text: string,
): TextReading {
  const out: TextReading = { words: [], excludes: [], filters: 0 };
  for (const segment of segments(schema, text)) {
    const reading = read(schema, segment.text);
    if (reading.kind === "word") out.words.push(reading.word);
    else if (reading.kind === "exclude") out.excludes.push(reading.word);
    else if (reading.complete) out.filters++;
  }
  return out;
}

/**
 * The plain words of the box, lowercased, that every row shown must hold
 * somewhere. Each word on its own: `web prod` finds a row named web01 that is
 * tagged prod. A filter still being written is left out.
 */
export function liveWords<Row>(
  schema: ListSearchSchema<Row>,
  text: string,
): string[] {
  return readText(schema, settledText(schema, text)).words;
}

/**
 * The values a typed list names: each as the rows spell it, or every value
 * holding a typed part (`node:pve` is each node with "pve" in its name, unless
 * the field takes exact values only), or, naming none, as typed.
 */
function resolveTyped<Row>(
  schema: ListSearchSchema<Row>,
  rows: readonly Row[],
  fieldKey: string,
  typed: string,
): string[] {
  const field = findField(schema, fieldKey);
  if (field?.kind !== "enum") return [];
  const tally = tallyValues(field, rows);
  const out: string[] = [];
  const add = (value: string) => {
    if (!out.some((v) => v.toLowerCase() === value.toLowerCase())) {
      out.push(value);
    }
  };
  for (const part of typed.split(",")) {
    const word = stripQuotes(part.trim());
    if (word === "") continue;
    const exact = resolveValue(field, tally, word);
    if (exact !== undefined) {
      add(exact);
      continue;
    }
    const lower = word.toLowerCase();
    const holding =
      field.exact === true
        ? []
        : orderedValues(field, tally).filter((v) =>
            v.toLowerCase().includes(lower),
          );
    if (holding.length > 0) holding.forEach(add);
    else add(word);
  }
  return out;
}

/**
 * The filters written into a text in Nexara's search syntax, and the text
 * left once they are taken out: `type:vm`, `status:running,paused`,
 * `!status:stopped` (or `-status:stopped`), `cpu>80%`, `cpu > 80`, `cpu 80`
 * (above), `uptime>1d`. A `-` or `!` before a bound turns it around. Plain
 * words, `name:` words, `-words` (which leave out the rows holding them) and
 * anything it cannot read stay text.
 */
export function parseTyped<Row>(
  schema: ListSearchSchema<Row>,
  rows: readonly Row[],
  text: string,
): { filters: ListFilter[]; text: string } {
  const filters: ListFilter[] = [];
  const left: string[] = [];
  for (const { text: piece } of segments(schema, text)) {
    const negated = NEGATED.test(piece);
    const body = negated ? piece.slice(1) : piece;

    const number = parseNumberTerm(schema, piece);
    if (number?.value !== undefined) {
      const op = number.op ?? "gt";
      filters.push({
        field: number.field.key,
        op: number.negated ? flip(op) : op,
        value: number.value,
      });
      continue;
    }

    const kv = KEY_VALUE.exec(body);
    const kvField =
      kv?.[1] !== undefined ? findField(schema, kv[1]) : undefined;
    if (kv?.[2] !== undefined && kvField?.kind === "enum") {
      const values = resolveTyped(schema, rows, kvField.key, kv[2]);
      if (values.length > 0) {
        filters.push({
          field: kvField.key,
          op: negated ? "not" : "is",
          values,
        });
        continue;
      }
    }

    left.push(piece);
  }
  return { filters, text: left.join(" ") };
}
