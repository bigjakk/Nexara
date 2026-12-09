import { useId, type ReactNode } from "react";
import { ListFilter } from "lucide-react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import { Sheet, SheetContent, SheetTitle } from "@/components/ui/sheet";
import { useIsMobile } from "@/hooks/useIsMobile";
import { cn } from "@/lib/utils";
import { offeredFields } from "@/lib/list-search/engine";
import type { ListQuery, ListSearchSchema } from "@/lib/list-search/types";
import { FilterEditor } from "./FilterEditor";

/** Shows or hides the filters panel; says how many filters are on. */
export function FiltersToggle({
  open,
  onOpenChange,
  count,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  count: number;
}) {
  const { t } = useTranslation("common");
  return (
    <Button
      variant="outline"
      size="sm"
      className="gap-1.5"
      aria-expanded={open}
      onClick={() => {
        onOpenChange(!open);
      }}
    >
      <ListFilter className="h-4 w-4" />
      {count > 0
        ? t("listSearch.filtersCount", { count })
        : t("listSearch.filters")}
    </Button>
  );
}

interface FacetPanelProps<Row extends object> {
  schema: ListSearchSchema<Row>;
  rows: readonly Row[];
  query: ListQuery;
  onQueryChange: (query: ListQuery) => void;
}

/** Every field worth filtering by, each with its values and their counts. */
export function FacetPanel<Row extends object>({
  schema,
  rows,
  query,
  onQueryChange,
}: FacetPanelProps<Row>) {
  const { t } = useTranslation("common");
  const id = useId();
  const fields = offeredFields(schema, rows, query.filters).filter(
    (field) => field.facet !== false,
  );
  return (
    <div className="space-y-4">
      {query.filters.length > 0 && (
        <Button
          variant="link"
          size="sm"
          className="h-auto p-0 text-[12.5px]"
          onClick={() => {
            onQueryChange({ ...query, filters: [] });
          }}
        >
          {t("listSearch.clearAll")}
        </Button>
      )}
      {fields.map((field) => (
        // A group, not a section: a dozen region landmarks would crowd them.
        <div
          key={field.key}
          role="group"
          aria-labelledby={`${id}-${field.key}`}
        >
          <h3
            id={`${id}-${field.key}`}
            className="mb-1 px-1.5 text-[12.5px] font-semibold"
          >
            {field.label}
          </h3>
          <FilterEditor
            schema={schema}
            rows={rows}
            query={query}
            onQueryChange={onQueryChange}
            field={field}
            limit={6}
          />
        </div>
      ))}
    </div>
  );
}

/**
 * A list beside its filters panel: a column at its left on a desktop, a sheet
 * on a phone. Closed, the list alone. "inset" is a column inside the list's
 * own panel; "page" is a panel of its own beside a page of panels.
 */
export function FacetLayout({
  open,
  onOpenChange,
  panel,
  children,
  variant = "inset",
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  panel: ReactNode;
  children: ReactNode;
  variant?: "inset" | "page";
}) {
  const { t } = useTranslation("common");
  const isMobile = useIsMobile();
  const column = open && !isMobile;
  // The list sits at the same place whether the column shows or not, so that
  // showing it does not remount the list (and lose its opened rows).
  return (
    <div
      className={cn(
        column && "flex min-w-0 items-start",
        column && variant === "page" && "gap-5",
      )}
    >
      {column && (
        <aside
          aria-label={t("listSearch.filters")}
          className={cn(
            "w-60 shrink-0",
            variant === "inset"
              ? "self-stretch border-r px-3 pb-3"
              : "panel rounded-[10px] px-3 py-3",
          )}
        >
          {panel}
        </aside>
      )}
      <div className={cn(column && "min-w-0 flex-1")}>{children}</div>
      {isMobile && (
        <Sheet open={open} onOpenChange={onOpenChange}>
          <SheetContent
            side="right"
            aria-describedby={undefined}
            className="w-[85vw] overflow-y-auto p-5"
          >
            <SheetTitle className="mb-3 text-base">
              {t("listSearch.filters")}
            </SheetTitle>
            {panel}
          </SheetContent>
        </Sheet>
      )}
    </div>
  );
}
