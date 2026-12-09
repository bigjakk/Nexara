import type { TFunction } from "i18next";
import { fieldByKey } from "@/lib/list-search/fields";
import {
  isEnumFilter,
  type ListFilter,
  type ListSearchSchema,
  type NumberUnit,
} from "@/lib/list-search/types";

/** A whole number as is; a fraction to one decimal. */
const plain = (n: number) => (Number.isInteger(n) ? String(n) : n.toFixed(1));

/**
 * A length of time in the largest unit that says it whole: "7 days", "24
 * hours" (days from two on, as "in the last 1 day" reads oddly).
 */
function spanText(t: TFunction, seconds: number): string {
  if (seconds >= 2 * 86400 && seconds % 86400 === 0) {
    return t("listSearch.span.days", { count: seconds / 86400 });
  }
  if (seconds >= 3600 && seconds % 3600 === 0) {
    return t("listSearch.span.hours", { count: seconds / 3600 });
  }
  if (seconds >= 60 && seconds % 60 === 0) {
    return t("listSearch.span.minutes", { count: seconds / 60 });
  }
  return t("listSearch.span.seconds", { count: Math.round(seconds) });
}

/** A bound as words: "above 80%", "more than 7 days", "in the last 24 hours". */
export function boundText(
  t: TFunction,
  unit: NumberUnit,
  op: "gt" | "lt",
  value: number,
): string {
  const shown =
    unit === "duration"
      ? spanText(t, value)
      : unit === "age"
        ? spanText(t, value * 3600)
        : plain(value);
  return t(`listSearch.bound.${unit}_${op}`, { value: shown });
}

/** Values as a chip says them: "a or b", "a, b or c", "a, b +2". */
export function valuesText(t: TFunction, values: readonly string[]): string {
  if (values.length > 3) {
    return `${values.slice(0, 2).join(", ")} ${t("listSearch.more", { count: values.length - 2 })}`;
  }
  if (values.length <= 1) return values.join("");
  return `${values.slice(0, -1).join(", ")} ${t("listSearch.or")} ${values.at(-1) ?? ""}`;
}

export interface FilterParts {
  field: string;
  /** "is", "is not", or "" before a bound. */
  verb: string;
  value: string;
}

/** A filter's words in three parts, for a chip to set apart. */
export function filterParts<Row>(
  t: TFunction,
  schema: ListSearchSchema<Row>,
  filter: ListFilter,
): FilterParts {
  const field = fieldByKey(schema, filter.field);
  const label = field?.label ?? filter.field;
  if (isEnumFilter(filter)) {
    return {
      field: label,
      verb: t(filter.op === "is" ? "listSearch.is" : "listSearch.isNot"),
      value: valuesText(t, filter.values),
    };
  }
  const unit = field?.kind === "number" ? field.unit : "count";
  return {
    field: label,
    verb: "",
    value: boundText(t, unit, filter.op, filter.value),
  };
}

/** A filter in words: "Status is Running", "CPU above 80%". */
export function filterText<Row>(
  t: TFunction,
  schema: ListSearchSchema<Row>,
  filter: ListFilter,
): string {
  const { field, verb, value } = filterParts(t, schema, filter);
  return [field, verb, value].filter(Boolean).join(" ");
}
