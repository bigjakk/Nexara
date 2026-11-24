import { useRef } from "react";
import { flushSync } from "react-dom";
import { useTranslation } from "react-i18next";
import { ChevronDown, ChevronUp } from "lucide-react";
import { Button } from "@/components/ui/button";
import type { ShowMoreList } from "@/hooks/useShowMore";
import { cn } from "@/lib/utils";

/**
 * The toggle under a panel's list from useShowMore: "Show 12 more", then
 * "Show fewer". Nothing for a list too short to fold.
 */
export function ShowMoreToggle({ list }: { list: ShowMoreList }) {
  const { t } = useTranslation("common");
  const ref = useRef<HTMLButtonElement>(null);
  if (!list.foldable) return null;

  const toggle = () => {
    if (!list.expanded) {
      list.setExpanded(true);
      return;
    }
    // Folded from the foot of a long list, the page would be left scrolled
    // past the panel: keep the toggle in view.
    flushSync(() => {
      list.setExpanded(false);
    });
    ref.current?.scrollIntoView({ block: "nearest" });
  };

  return (
    // While folded, the hidden rows follow the last row shown, so it keeps
    // its own bottom border: the toggle draws the line only once opened.
    <div className={cn("px-[18px] pt-2.5", list.expanded && "border-t")}>
      <Button
        ref={ref}
        variant="link"
        size="sm"
        className="h-auto gap-1 p-0"
        aria-expanded={list.expanded}
        onClick={toggle}
      >
        {list.expanded ? (
          <ChevronUp aria-hidden="true" />
        ) : (
          <ChevronDown aria-hidden="true" />
        )}
        {list.expanded
          ? t("showFewerRows")
          : t("showMoreRows", { count: list.hidden })}
      </Button>
    </div>
  );
}
