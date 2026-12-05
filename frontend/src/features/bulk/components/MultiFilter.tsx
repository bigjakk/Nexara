import { ChevronDown } from "lucide-react";
import { useTranslation } from "react-i18next";

import { Button } from "@/components/ui/button";
import {
  DropdownMenu,
  DropdownMenuCheckboxItem,
  DropdownMenuContent,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";

/** A filter that takes several of `options`: none ticked lets everything through. */
export function MultiFilter({
  label,
  options,
  value,
  onChange,
}: {
  label: string;
  options: readonly string[];
  value: readonly string[];
  onChange: (next: string[]) => void;
}) {
  const { t } = useTranslation("clusters");
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button
          variant="outline"
          size="sm"
          className="w-full justify-between"
          aria-label={label}
        >
          <span className="truncate">
            {value.length > 0 ? value.join(", ") : t("bulkActions.all")}
          </span>
          <ChevronDown className="h-4 w-4 shrink-0 opacity-50" />
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="start" className="max-h-64 overflow-auto">
        {options.length === 0 && (
          <p className="px-2 py-1.5 text-sm text-muted-foreground">
            {t("bulkActions.none")}
          </p>
        )}
        {options.map((option) => (
          <DropdownMenuCheckboxItem
            key={option}
            checked={value.includes(option)}
            onSelect={(e) => {
              e.preventDefault();
            }}
            onCheckedChange={(checked) => {
              onChange(
                checked
                  ? [...value, option]
                  : value.filter((v) => v !== option),
              );
            }}
          >
            {option}
          </DropdownMenuCheckboxItem>
        ))}
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
