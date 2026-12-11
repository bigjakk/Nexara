import { useMemo, useRef, useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Segmented } from "@/components/ui/segmented";
import { NativeSelect } from "@/components/page/Field";
import { cn } from "@/lib/utils";
import {
  countWith,
  filterRows,
  liveSearch,
  putFilter,
  replaceFilter,
  toggleValue,
  valueCounts,
  withFilter,
} from "@/lib/list-search/engine";
import {
  isEnumFilter,
  type EnumField,
  type ListQuery,
  type ListSearchSchema,
  type NumberField,
  type NumberFilter,
  type SearchField,
} from "@/lib/list-search/types";
import { boundText } from "./filter-text";

export interface FilterEditorProps<Row extends object> {
  schema: ListSearchSchema<Row>;
  rows: readonly Row[];
  query: ListQuery;
  onQueryChange: (query: ListQuery) => void;
  field: SearchField<Row>;
  /** The chip's filter; without it, the field's first. */
  index?: number | undefined;
  /** Values shown before "Show more"; every one, scrolling, when undefined. */
  limit?: number | undefined;
}

/**
 * One field's filter, changed as it is clicked: values to tick, each with the
 * rows it would show beside the other fields' filters; or a number's bounds.
 * A chip's popover and the filters panel both use it.
 */
export function FilterEditor<Row extends object>(
  props: FilterEditorProps<Row>,
) {
  const { field } = props;
  return field.kind === "enum" ? (
    <EnumEditor {...props} field={field} />
  ) : (
    <NumberEditor {...props} field={field} />
  );
}

/** Values past which the editor offers a box to find one. */
const FIND_FROM = 8;

/**
 * The query, held at its previous object while nothing the counts read has
 * changed: its filters, and the filters and words typed in full. A keystroke
 * that only lengthens a filter being written leaves the counts alone.
 */
function useSettledQuery<Row extends object>(
  schema: ListSearchSchema<Row>,
  rows: readonly Row[],
  query: ListQuery,
): ListQuery {
  const live = liveSearch(schema, rows, query);
  const key = JSON.stringify([
    query.filters,
    live.filters,
    live.words,
    live.excludes,
  ]);
  const [kept, setKept] = useState({ key, query });
  if (kept.key !== key) setKept({ key, query });
  return kept.key === key ? kept.query : query;
}

function EnumEditor<Row extends object>({
  schema,
  rows,
  query,
  onQueryChange,
  field,
  index,
  limit,
}: FilterEditorProps<Row> & { field: EnumField<Row> }) {
  const { t } = useTranslation("common");
  const at =
    index ??
    query.filters.findIndex((f) => f.field === field.key && isEnumFilter(f));
  const found = at >= 0 ? query.filters[at] : undefined;
  const current =
    found !== undefined && isEnumFilter(found) ? found : undefined;
  const [find, setFind] = useState("");
  const [expanded, setExpanded] = useState(false);

  const settled = useSettledQuery(schema, rows, query);
  const counts = useMemo(
    () => valueCounts(schema, rows, settled, field),
    [schema, rows, settled, field],
  );
  const ticked = (value: string) =>
    current?.values.some((v) => v.toLowerCase() === value.toLowerCase()) ??
    false;
  // A value typed that no row holds still shows, ticked, to be unticked.
  const listed = [
    ...(current?.values ?? [])
      .filter(
        (v) => !counts.some((c) => c.value.toLowerCase() === v.toLowerCase()),
      )
      .map((value) => ({ value, count: 0 })),
    ...counts,
  ];
  const wanted = find.trim().toLowerCase();
  const matching =
    wanted === ""
      ? listed
      : listed.filter((c) => c.value.toLowerCase().includes(wanted));
  const cut = limit !== undefined && !expanded && wanted === "";
  // Past the limit, a ticked value still shows.
  const shown = cut
    ? matching.filter((c, i) => i < limit || ticked(c.value))
    : matching;
  const hidden = matching.length - shown.length;

  const toggle = (value: string) => {
    onQueryChange({
      ...query,
      filters:
        current !== undefined
          ? toggleValue(query.filters, field.key, value, at)
          : withFilter(query.filters, {
              field: field.key,
              op: "is",
              values: [value],
            }),
    });
  };
  // A filter switched to the other op joins one of the field already there.
  const setOp = (op: "is" | "not") => {
    if (current === undefined || op === current.op) return;
    const others = replaceFilter(query.filters, at, null);
    const joined = others.some((f) => f.field === field.key && f.op === op);
    onQueryChange({
      ...query,
      filters: joined
        ? withFilter(others, { ...current, op })
        : replaceFilter(query.filters, at, { ...current, op }),
    });
  };

  return (
    <div className="space-y-1.5">
      {/* Shown once a value is ticked: ticking makes an "is" filter. */}
      {current !== undefined && (
        <Segmented
          aria-label={field.label}
          value={current.op}
          onValueChange={setOp}
          options={[
            { value: "is", label: t("listSearch.is") },
            { value: "not", label: t("listSearch.isNot") },
          ]}
        />
      )}
      {listed.length > FIND_FROM && (
        <Input
          type="search"
          aria-label={t("listSearch.findValue")}
          placeholder={t("listSearch.findValue")}
          value={find}
          onChange={(e) => {
            setFind(e.target.value);
          }}
          className="h-7 px-2 md:text-[13px]"
        />
      )}
      <div className={cn(limit === undefined && "max-h-64 overflow-y-auto")}>
        {shown.map(({ value, count }) => (
          <label
            key={value}
            className={cn(
              "flex cursor-pointer items-center gap-2 rounded-sm px-1.5 py-1 text-[13px] hover:bg-accent",
              count === 0 && !ticked(value) && "opacity-50",
            )}
          >
            <Checkbox
              checked={ticked(value)}
              aria-label={`${value}, ${t("listSearch.results", { count })}`}
              onCheckedChange={() => {
                toggle(value);
              }}
            />
            <span className="min-w-0 flex-1 truncate">{value}</span>
            <span className="text-[12px] tabular-nums text-muted-foreground">
              {count}
            </span>
          </label>
        ))}
      </div>
      {(hidden > 0 ||
        (expanded && limit !== undefined && listed.length > limit)) && (
        <Button
          variant="link"
          size="sm"
          className="h-auto px-1.5 py-0 text-[12.5px]"
          onClick={() => {
            setExpanded((e) => !e);
          }}
        >
          {expanded
            ? t("listSearch.showFewer")
            : t("listSearch.showMore", { count: hidden })}
        </Button>
      )}
    </div>
  );
}

/** A choice's dot, filled while it is the filter's. */
function Dot({ pressed }: { pressed: boolean }) {
  return (
    <span
      aria-hidden="true"
      className={cn(
        "grid h-4 w-4 shrink-0 place-items-center rounded-full border border-muted-foreground/60",
        pressed && "border-primary",
      )}
    >
      {pressed && <span className="h-2 w-2 rounded-full bg-primary" />}
    </span>
  );
}

/** One choice of bound: pressed when it is the filter's. */
function BoundRow({
  pressed,
  onSelect,
  children,
  count,
}: {
  pressed: boolean;
  onSelect: () => void;
  children: ReactNode;
  count: number;
}) {
  return (
    <button
      type="button"
      aria-pressed={pressed}
      onClick={onSelect}
      className={cn(
        "flex w-full items-center gap-2 rounded-sm px-1.5 py-1 text-left text-[13px] outline-hidden hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring",
        count === 0 && !pressed && "opacity-50",
      )}
    >
      <Dot pressed={pressed} />
      {/* The space is for a screen reader: flex layout drops it. */}
      <span className="min-w-0 flex-1 truncate">{children}</span>{" "}
      <span className="text-[12px] tabular-nums text-muted-foreground">
        {count}
      </span>
    </button>
  );
}

const sentence = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);

function NumberEditor<Row extends object>({
  schema,
  rows,
  query,
  onQueryChange,
  field,
  index,
}: FilterEditorProps<Row> & { field: NumberField<Row> }) {
  const { t } = useTranslation("common");
  const at =
    index ??
    query.filters.findIndex((f) => f.field === field.key && !isEnumFilter(f));
  const found = at >= 0 ? query.filters[at] : undefined;
  const current =
    found !== undefined && !isEnumFilter(found) ? found : undefined;
  const choices: NumberFilter[] = field.presets.map((p) => ({
    field: field.key,
    op: p.op,
    value: p.value,
  }));
  const onPreset =
    current !== undefined &&
    choices.some((p) => p.op === current.op && p.value === current.value);
  // A number typed in: percentages and counts. Times keep to their presets,
  // with a bound typed in the box listed beside them.
  const typed = field.unit === "percent" || field.unit === "count";
  if (current !== undefined && !onPreset && !typed) choices.push(current);
  const settled = useSettledQuery(schema, rows, query);
  const anyCount = useMemo(
    // Pressing Any drops only this bound; the field's other end stays.
    () =>
      filterRows(schema, rows, {
        ...settled,
        filters: replaceFilter(settled.filters, at, null),
      }).length,
    [schema, rows, settled, at],
  );
  const choiceCounts = useMemo(
    () => choices.map((choice) => countWith(schema, rows, settled, choice, at)),
    // `choices` is made again each render; its content follows these.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [schema, rows, settled, at, field, current],
  );
  const isCustom = current !== undefined && !onPreset;
  const [customOp, setCustomOp] = useState<"gt" | "lt">(current?.op ?? "gt");
  const [customText, setCustomText] = useState(
    isCustom ? String(current.value) : "",
  );
  const inputRef = useRef<HTMLInputElement>(null);
  // The filter changed elsewhere (the box, a chip's editor): the row shows the
  // bound now applied, or nothing once the bound is not one of its own.
  const [seen, setSeen] = useState(current);
  if (seen !== current) {
    setSeen(current);
    if (current !== undefined && !onPreset) {
      if (current.op !== customOp || current.value !== Number(customText)) {
        setCustomOp(current.op);
        setCustomText(String(current.value));
      }
    } else if (customText !== "") {
      setCustomText("");
    }
  }

  const set = (next: NumberFilter | null) => {
    const filters =
      at >= 0
        ? next === null
          ? replaceFilter(query.filters, at, null)
          : putFilter(query.filters, at, next)
        : next !== null
          ? withFilter(query.filters, next)
          : query.filters;
    onQueryChange({ ...query, filters });
  };
  const choose = (next: NumberFilter | null) => {
    setCustomText("");
    set(next);
  };
  const customValue = Number(customText);
  const custom: NumberFilter | undefined =
    customText.trim() !== "" && Number.isFinite(customValue)
      ? { field: field.key, op: customOp, value: customValue }
      : undefined;
  // An emptied box drops the bound it was applying.
  const applyCustom = (op: "gt" | "lt", text: string) => {
    if (text.trim() === "") {
      if (isCustom) set(null);
      return;
    }
    const n = Number(text);
    if (!Number.isFinite(n)) return;
    set({
      field: field.key,
      op,
      value: field.unit === "percent" ? Math.min(100, Math.max(0, n)) : n,
    });
  };

  return (
    <div>
      <div role="group" aria-label={field.label}>
        <BoundRow
          pressed={current === undefined}
          onSelect={() => {
            choose(null);
          }}
          count={anyCount}
        >
          {t("listSearch.any")}
        </BoundRow>
        {choices.map((choice, i) => (
          <BoundRow
            key={`${choice.op}${String(choice.value)}`}
            pressed={
              current?.op === choice.op && current.value === choice.value
            }
            onSelect={() => {
              choose(choice);
            }}
            count={choiceCounts[i] ?? 0}
          >
            {sentence(boundText(t, field.unit, choice.op, choice.value))}
          </BoundRow>
        ))}
      </div>
      {typed && (
        // A bound of the user's own, as one more row of the choices: its dot
        // pressed while it is the filter, and pressing it applies the bound.
        <div
          className={cn(
            "flex items-center gap-1.5 rounded-sm px-1.5 py-1 text-[13px]",
            custom === undefined && "text-muted-foreground",
          )}
        >
          <button
            type="button"
            aria-pressed={isCustom}
            aria-label={t("listSearch.customBound", { field: field.label })}
            onClick={() => {
              if (custom !== undefined) applyCustom(customOp, customText);
              else inputRef.current?.focus();
            }}
            className="rounded-full outline-hidden focus-visible:ring-2 focus-visible:ring-ring"
          >
            <Dot pressed={isCustom} />
          </button>
          <NativeSelect
            aria-label={t("listSearch.customComparison", {
              field: field.label,
            })}
            value={customOp}
            onChange={(e) => {
              const op = e.target.value === "lt" ? "lt" : "gt";
              setCustomOp(op);
              applyCustom(op, customText);
            }}
            className="h-7 w-auto shrink-0 px-1.5 md:text-[13px]"
          >
            <option value="gt">
              {t(
                field.unit === "count"
                  ? "listSearch.moreThan"
                  : "listSearch.above",
              )}
            </option>
            <option value="lt">
              {t(
                field.unit === "count"
                  ? "listSearch.fewerThan"
                  : "listSearch.below",
              )}
            </option>
          </NativeSelect>
          <Input
            ref={inputRef}
            type="number"
            inputMode="decimal"
            min={0}
            max={field.unit === "percent" ? 100 : undefined}
            aria-label={t("listSearch.customValue", { field: field.label })}
            value={customText}
            onChange={(e) => {
              setCustomText(e.target.value);
              applyCustom(customOp, e.target.value);
            }}
            className="h-7 w-10 shrink-0 px-1.5 tabular-nums md:text-[13px] [appearance:textfield] [&::-webkit-inner-spin-button]:appearance-none [&::-webkit-outer-spin-button]:appearance-none"
          />
          {field.unit === "percent" && (
            <span className="text-muted-foreground">%</span>
          )}
          {custom !== undefined && (
            <span className="ml-auto pl-1 text-[12px] tabular-nums text-muted-foreground">
              {countWith(schema, rows, settled, custom, at)}
            </span>
          )}
        </div>
      )}
    </div>
  );
}
