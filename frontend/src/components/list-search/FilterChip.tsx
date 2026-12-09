import { useId } from "react";
import { X } from "lucide-react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from "@/components/ui/popover";
import { replaceFilter } from "@/lib/list-search/engine";
import { fieldByKey } from "@/lib/list-search/fields";
import type { ListQuery, ListSearchSchema } from "@/lib/list-search/types";
import { FilterEditor } from "./FilterEditor";
import { filterParts, filterText } from "./filter-text";

interface FilterChipProps<Row extends object> {
  schema: ListSearchSchema<Row>;
  rows: readonly Row[];
  query: ListQuery;
  onQueryChange: (query: ListQuery) => void;
  index: number;
  /** Whether its editor is open: the box keeps it, by place. */
  open: boolean;
  onOpenChange: (open: boolean) => void;
  /** After the chip removes itself, for focus to go somewhere that stays. */
  onRemoved?: (() => void) | undefined;
}

/**
 * One filter in the box: "Status is Running". Clicking it opens its editor;
 * the cross removes it.
 */
export function FilterChip<Row extends object>({
  schema,
  rows,
  query,
  onQueryChange,
  index,
  open,
  onOpenChange,
  onRemoved,
}: FilterChipProps<Row>) {
  const { t } = useTranslation("common");
  const titleId = useId();
  const filter = query.filters[index];
  const field = filter ? fieldByKey(schema, filter.field) : undefined;
  if (filter === undefined) return null;
  const parts = filterParts(t, schema, filter);
  const text = filterText(t, schema, filter);
  const remove = () => {
    onQueryChange({
      ...query,
      filters: replaceFilter(query.filters, index, null),
    });
    onRemoved?.();
  };
  return (
    <Popover open={open} onOpenChange={onOpenChange}>
      <span className="inline-flex h-6 min-w-0 max-w-full items-center rounded-[6px] bg-primary/10 text-[12.5px] leading-none dark:bg-primary/20">
        <PopoverTrigger asChild>
          <button
            type="button"
            aria-label={t("listSearch.changeFilter", { filter: text })}
            className="flex h-full min-w-0 items-center gap-1 rounded-l-[6px] pl-2 pr-1 outline-hidden hover:bg-primary/10 focus-visible:ring-2 focus-visible:ring-ring"
          >
            <span className="shrink-0 text-muted-foreground">
              {parts.field}
              {parts.verb !== "" && ` ${parts.verb}`}
            </span>
            <span className="truncate font-medium">{parts.value}</span>
          </button>
        </PopoverTrigger>
        <button
          type="button"
          aria-label={t("listSearch.removeNamed", { filter: text })}
          onClick={remove}
          className="grid h-full w-5 shrink-0 place-items-center rounded-r-[6px] text-muted-foreground outline-hidden hover:bg-primary/10 hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring"
        >
          <X aria-hidden="true" className="h-3 w-3" />
        </button>
      </span>
      {field !== undefined && (
        <PopoverContent
          align="start"
          aria-labelledby={titleId}
          className="w-72 p-3"
        >
          <h3 id={titleId} className="mb-2 text-[13px] font-semibold">
            {field.label}
          </h3>
          <FilterEditor
            schema={schema}
            rows={rows}
            query={query}
            onQueryChange={onQueryChange}
            field={field}
            index={index}
          />
          <div className="mt-2 border-t pt-2">
            <Button
              variant="ghost"
              size="sm"
              className="h-7 px-2 text-[12.5px]"
              onClick={remove}
            >
              {t("listSearch.removeFilter")}
            </Button>
          </div>
        </PopoverContent>
      )}
    </Popover>
  );
}
