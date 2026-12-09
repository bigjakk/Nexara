import {
  useEffect,
  useId,
  useImperativeHandle,
  useMemo,
  useRef,
  useState,
  type KeyboardEvent,
  type ReactNode,
  type Ref,
} from "react";
import { Search, X } from "lucide-react";
import { useTranslation } from "react-i18next";
import type { TFunction } from "i18next";
import { cn } from "@/lib/utils";
import { EMPTY_QUERY, withFilter } from "@/lib/list-search/engine";
import { parseTyped, settledText } from "@/lib/list-search/parse";
import {
  suggest,
  suggestionKey,
  type Suggestion,
  type SuggestionGroup,
} from "@/lib/list-search/suggest";
import type { ListQuery, ListSearchSchema } from "@/lib/list-search/types";
import { FilterChip } from "./FilterChip";
import { boundText, filterParts } from "./filter-text";
import { wordRanges } from "@/lib/list-search/word-ranges";

interface ListSearchProps<Row extends object> {
  schema: ListSearchSchema<Row>;
  /** Every row of the list: what values and counts are read from. */
  rows: readonly Row[];
  query: ListQuery;
  onQueryChange: (query: ListQuery) => void;
  /** Names the box for assistive tech. */
  "aria-label": string;
  placeholder?: string | undefined;
  className?: string | undefined;
  /** For the list to put focus back in the box, as NoMatches does. */
  handle?: Ref<ListSearchHandle> | undefined;
}

export interface ListSearchHandle {
  /** Focus the box without opening its list. */
  focus: () => void;
}

/** Words left in the box, ready for the next: "", or ending in a space. */
const spaced = (text: string) => {
  const trimmed = text.trimEnd();
  return trimmed === "" ? "" : `${trimmed} `;
};

/** `text` with the typed part marked. */
function marked(text: string, hit: string): ReactNode {
  const [range] = wordRanges(text, hit === "" ? [] : [hit]);
  if (range === undefined) return text;
  return (
    <>
      {text.slice(0, range[0])}
      <mark className="rounded-[2px] bg-primary/15 text-inherit dark:bg-primary/25">
        {text.slice(range[0], range[1])}
      </mark>
      {text.slice(range[1])}
    </>
  );
}

function groupTitle<Row>(t: TFunction, group: SuggestionGroup<Row>) {
  switch (group.key) {
    case "hints":
      return t("listSearch.suggested");
    case "fields":
      return t("listSearch.narrowBy");
    case "values":
      return t("listSearch.matches");
    case "field":
      return group.field?.label;
    case "text":
      return undefined;
  }
}

function ItemBody<Row extends object>({
  schema,
  item,
  inField,
}: {
  schema: ListSearchSchema<Row>;
  item: Suggestion<Row>;
  /** Under its field's own heading: the field is not named again. */
  inField: boolean;
}) {
  const { t } = useTranslation("common");
  if (item.kind === "filter") {
    const parts = filterParts(t, schema, item.filter);
    const values = "values" in item.filter ? item.filter.values.length : 0;
    return (
      <>
        {!inField && (
          <span className="shrink-0 rounded-[5px] bg-foreground/[0.07] px-1.5 py-px text-[11.5px] text-muted-foreground">
            {parts.field}
          </span>
        )}
        {/* The spaces between the parts are for a screen reader: flex
            layout drops them. */}{" "}
        {parts.verb !== "" && (
          <span className="shrink-0 text-muted-foreground">{parts.verb}</span>
        )}{" "}
        <span className="min-w-0 truncate font-medium">
          {item.any === true
            ? t("listSearch.anyOf", { count: values })
            : marked(parts.value, item.hit)}
        </span>{" "}
        <span className="ml-auto shrink-0 pl-3 text-[12px] tabular-nums text-muted-foreground">
          {t("listSearch.results", { count: item.count })}
        </span>
      </>
    );
  }
  if (item.kind === "field") {
    const { field } = item;
    const samples =
      field.kind === "enum"
        ? item.samples
        : field.presets.map((p) => boundText(t, field.unit, p.op, p.value));
    return (
      <>
        <code className="shrink-0 font-mono text-[12px]">
          {field.key}
          {field.kind === "enum" ? ":" : ""}
        </code>{" "}
        <span className="shrink-0">{field.label}</span>{" "}
        <span className="min-w-0 truncate text-muted-foreground">
          {samples.join(", ")}
        </span>
      </>
    );
  }
  return (
    <>
      <Search
        aria-hidden="true"
        className="h-3.5 w-3.5 shrink-0 text-muted-foreground"
      />
      <span className="min-w-0 truncate">
        {t("listSearch.searchEverything", { text: item.text })}
      </span>{" "}
      <kbd
        aria-hidden="true"
        className="ml-auto shrink-0 rounded border px-1 font-sans text-[11px] text-muted-foreground"
      >
        Enter
      </kbd>
    </>
  );
}

/**
 * A list's search box. Plain words narrow the list as they are typed, each
 * on its own. The list under the box reads what is being typed: a value
 * (`pve-02`) as the fields that hold it, `node:` as the field's values,
 * `cpu 80` as a bound. A pick, or Enter on Nexara's search syntax
 * (`type:vm cpu>80%`), makes it a chip; a chip opens its editor.
 */
export function ListSearch<Row extends object>({
  schema,
  rows,
  query,
  onQueryChange,
  "aria-label": label,
  placeholder,
  className,
  handle,
}: ListSearchProps<Row>) {
  const { t } = useTranslation("common");
  const inputRef = useRef<HTMLInputElement>(null);
  const quietFocus = useRef(false);
  const id = useId();
  const listId = `${id}-list`;
  const [open, setOpen] = useState(false);
  // The highlighted item, by its key, so that a refresh that reorders the
  // list keeps it. Null: the default, which is the first item while a filter
  // is being written (`node:pv`), and none for plain words, so Enter keeps
  // them.
  const [active, setActive] = useState<string | null>(null);

  const suggestions = useMemo(
    () => (open ? suggest(schema, rows, query) : null),
    [open, schema, rows, query],
  );
  const items = useMemo(
    () => suggestions?.groups.flatMap((g) => g.items) ?? [],
    [suggestions],
  );
  const activeIndex =
    active !== null
      ? items.findIndex((item) => suggestionKey(item) === active)
      : suggestions?.defaultFirst === true && items.length > 0
        ? 0
        : -1;
  const shown = suggestions !== null && items.length > 0;

  // The highlighted item in sight, in a list that scrolls.
  useEffect(() => {
    if (!shown || activeIndex < 0) return;
    document
      .getElementById(`${id}-o${String(activeIndex)}`)
      ?.scrollIntoView({ block: "nearest" });
  }, [shown, activeIndex, id]);

  /** Back into the box without opening the list. */
  const refocus = () => {
    quietFocus.current = true;
    inputRef.current?.focus();
    quietFocus.current = false;
  };

  // A chip that removed itself from its own editor (the last value unticked,
  // Any picked) took the focus with it: it comes back to the box rather than
  // to the page.
  const rescue = useRef(false);
  // The chip whose editor is open, by place. A chip that goes closes it, so
  // the editor never passes to the chip that moves into its place.
  const [openChip, setOpenChip] = useState<number | null>(null);
  const chipChange = (next: ListQuery) => {
    if (next.filters.length < query.filters.length) setOpenChip(null);
    rescue.current = true;
    onQueryChange(next);
  };
  useEffect(() => {
    if (!rescue.current) return;
    rescue.current = false;
    const at = document.activeElement;
    if (at === null || at === document.body) refocus();
  });
  useImperativeHandle(handle, () => ({ focus: refocus }), []);

  const pick = (item: Suggestion<Row>) => {
    if (suggestions === null) return;
    const before = query.text.slice(0, suggestions.term.start);
    if (item.kind === "filter") {
      // The pick takes whatever else was typed in the search syntax along.
      const typed = parseTyped(schema, rows, before);
      onQueryChange({
        filters: [...typed.filters, item.filter].reduce(
          withFilter,
          query.filters,
        ),
        text: spaced(typed.text),
      });
      setOpen(false);
    } else if (item.kind === "field") {
      const key = item.field.key + (item.field.kind === "enum" ? ":" : " ");
      onQueryChange({ ...query, text: before + key });
    } else {
      setOpen(false);
    }
    setActive(null);
  };

  /**
   * Enter with nothing picked, or leaving the box: what is typed in the search
   * syntax becomes chips. The words left end in a space, so that a `-word`
   * at the end applies at once.
   */
  const commit = () => {
    const typed = parseTyped(schema, rows, query.text);
    if (
      typed.filters.length > 0 ||
      settledText(schema, query.text) !== query.text
    ) {
      onQueryChange({
        filters: typed.filters.reduce(withFilter, query.filters),
        text: spaced(typed.text),
      });
    }
    setOpen(false);
    setActive(null);
  };

  const onKeyDown = (e: KeyboardEvent<HTMLInputElement>) => {
    switch (e.key) {
      case "ArrowDown":
      case "ArrowUp": {
        e.preventDefault();
        if (!open) {
          setOpen(true);
          setActive(null);
          return;
        }
        if (items.length === 0) return;
        const step = e.key === "ArrowDown" ? 1 : -1;
        const from =
          activeIndex >= 0 ? activeIndex : step === 1 ? -1 : items.length;
        const next = items[(from + step + items.length) % items.length];
        if (next !== undefined) setActive(suggestionKey(next));
        return;
      }
      case "Enter": {
        e.preventDefault();
        const item = shown && activeIndex >= 0 ? items[activeIndex] : undefined;
        if (item !== undefined) pick(item);
        else commit();
        return;
      }
      case "Escape": {
        if (shown) {
          e.preventDefault();
          e.stopPropagation();
          setOpen(false);
        } else if (query.text !== "") {
          e.preventDefault();
          e.stopPropagation();
          onQueryChange({ ...query, text: "" });
        }
        return;
      }
      case "Backspace": {
        if (query.text === "" && query.filters.length > 0) {
          e.preventDefault();
          onQueryChange({ ...query, filters: query.filters.slice(0, -1) });
        }
        return;
      }
      case "Tab":
        setOpen(false);
        return;
    }
  };

  let index = -1;
  return (
    <div className={cn("relative min-w-0", className)}>
      <div
        className="flex min-h-8 w-full cursor-text flex-wrap items-center gap-1 rounded-md border border-input bg-transparent py-[3px] pl-2 pr-7 focus-within:ring-1 focus-within:ring-ring"
        onMouseDown={(e) => {
          if (e.target === e.currentTarget) {
            e.preventDefault();
            inputRef.current?.focus();
          }
        }}
      >
        <Search
          aria-hidden="true"
          className="mx-0.5 h-4 w-4 shrink-0 text-muted-foreground"
        />
        {query.filters.map((_, i) => (
          <FilterChip
            // By place, not by field and op: a chip whose op is changed in
            // its editor stays the same chip, its editor open.
            key={i}
            schema={schema}
            rows={rows}
            query={query}
            onQueryChange={chipChange}
            index={i}
            open={openChip === i}
            onOpenChange={(open) => {
              setOpenChip(open ? i : null);
            }}
            onRemoved={() => {
              setOpenChip(null);
              refocus();
            }}
          />
        ))}
        <input
          ref={inputRef}
          type="text"
          role="combobox"
          aria-label={label}
          aria-expanded={shown}
          aria-controls={shown ? listId : undefined}
          aria-autocomplete="list"
          aria-activedescendant={
            shown && activeIndex >= 0
              ? `${id}-o${String(activeIndex)}`
              : undefined
          }
          autoComplete="off"
          spellCheck={false}
          value={query.text}
          placeholder={
            query.filters.length === 0
              ? (placeholder ?? t("listSearch.placeholder"))
              : undefined
          }
          onChange={(e) => {
            onQueryChange({ ...query, text: e.target.value });
            setActive(null);
            setOpen(true);
          }}
          onFocus={() => {
            if (!quietFocus.current) setOpen(true);
          }}
          onClick={() => {
            setOpen(true);
          }}
          onBlur={(e) => {
            // The window losing focus is not leaving the box: a half-typed
            // filter stays as it is.
            if (document.activeElement === e.currentTarget) return;
            // What was typed in the syntax applies as chips, so that the box
            // never reads as a filter it is not applying.
            commit();
            setActive(null);
          }}
          onKeyDown={onKeyDown}
          className={cn(
            "h-6 flex-1 bg-transparent text-base outline-hidden placeholder:text-muted-foreground md:text-sm",
            // Beside chips the box has no placeholder, and a narrow input keeps
            // it on their line instead of opening an empty one below them.
            query.filters.length > 0 ? "min-w-[4rem]" : "min-w-[7rem]",
          )}
        />
      </div>
      {(query.text !== "" || query.filters.length > 0) && (
        <button
          type="button"
          aria-label={t("listSearch.clear")}
          onClick={() => {
            onQueryChange(EMPTY_QUERY);
            refocus();
          }}
          className="absolute right-1.5 top-1.5 grid h-5 w-5 place-items-center rounded-sm text-muted-foreground outline-hidden hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring"
        >
          <X aria-hidden="true" className="h-3.5 w-3.5" />
        </button>
      )}
      {shown && (
        <div
          id={listId}
          role="listbox"
          aria-label={t("listSearch.suggestions")}
          // Keeps focus in the box while an item is clicked.
          onMouseDown={(e) => {
            e.preventDefault();
          }}
          className="absolute inset-x-0 top-full z-50 mt-1 max-h-80 overflow-y-auto rounded-md border bg-popover p-1 text-popover-foreground shadow-md"
        >
          {suggestions.groups.map((group) => {
            const title = groupTitle(t, group);
            const titleId = `${id}-g-${group.key}`;
            return (
              <div
                key={group.key}
                role="group"
                aria-labelledby={title !== undefined ? titleId : undefined}
              >
                {title !== undefined && (
                  <div
                    id={titleId}
                    className="px-2 pb-1 pt-1.5 text-[11.5px] font-medium text-muted-foreground"
                  >
                    {title}
                  </div>
                )}
                {group.items.map((item) => {
                  index++;
                  const at = index;
                  return (
                    <div
                      key={at}
                      id={`${id}-o${String(at)}`}
                      role="option"
                      aria-selected={at === activeIndex}
                      onClick={() => {
                        pick(item);
                      }}
                      onMouseMove={() => {
                        if (at !== activeIndex) setActive(suggestionKey(item));
                      }}
                      className={cn(
                        "flex cursor-default items-center gap-2 rounded-sm px-2 py-1.5 text-[13px]",
                        at === activeIndex &&
                          "bg-accent text-accent-foreground",
                      )}
                    >
                      <ItemBody
                        schema={schema}
                        item={item}
                        inField={group.key === "field"}
                      />
                    </div>
                  );
                })}
              </div>
            );
          })}
        </div>
      )}
    </div>
  );
}
