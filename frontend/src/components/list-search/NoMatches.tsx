import { useMemo } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import { relaxations, replaceFilter } from "@/lib/list-search/engine";
import type { ListQuery, ListSearchSchema } from "@/lib/list-search/types";
import { filterText } from "./filter-text";

interface NoMatchesProps<Row extends object> {
  schema: ListSearchSchema<Row>;
  rows: readonly Row[];
  query: ListQuery;
  onQueryChange: (query: ListQuery) => void;
  /** After a pick, which removes these buttons: where focus goes instead. */
  onDone?: (() => void) | undefined;
}

/**
 * What an empty list says while searching: that nothing matches, and each
 * filter (or the text) whose removal alone would bring rows back, with how many.
 */
export function NoMatches<Row extends object>({
  schema,
  rows,
  query,
  onQueryChange,
  onDone,
}: NoMatchesProps<Row>) {
  const { t } = useTranslation("common");
  const options = useMemo(
    () => relaxations(schema, rows, query),
    [schema, rows, query],
  );
  return (
    <div className="flex flex-col items-center gap-2.5 py-6 text-center">
      <p className="text-sm text-muted-foreground">
        {t("listSearch.nothingMatches")}
      </p>
      {options.length > 0 && (
        <div className="flex max-w-full flex-wrap justify-center gap-2 whitespace-normal">
          {options.map((option) => {
            const filter =
              option.kind === "filter"
                ? query.filters[option.index]
                : undefined;
            return (
              <Button
                key={option.kind === "filter" ? option.index : "text"}
                variant="outline"
                size="sm"
                className="h-auto min-h-8 flex-wrap justify-center whitespace-normal py-1"
                // Leaves focus where it is: a box losing it turns what was
                // typed into chips, which would change what this button offers.
                onMouseDown={(e) => {
                  e.preventDefault();
                }}
                onClick={() => {
                  onQueryChange(
                    option.kind === "filter"
                      ? {
                          ...query,
                          filters: replaceFilter(
                            query.filters,
                            option.index,
                            null,
                          ),
                        }
                      : { ...query, text: "" },
                  );
                  onDone?.();
                }}
              >
                {filter !== undefined
                  ? t("listSearch.dropFilter", {
                      filter: filterText(t, schema, filter),
                    })
                  : t("listSearch.dropText")}{" "}
                <span className="font-normal tabular-nums text-muted-foreground">
                  {t("listSearch.results", { count: option.count })}
                </span>
              </Button>
            );
          })}
        </div>
      )}
    </div>
  );
}
