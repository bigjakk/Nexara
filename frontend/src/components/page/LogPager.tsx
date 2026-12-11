import {
  ChevronLeft,
  ChevronRight,
  ChevronsLeft,
  ChevronsRight,
} from "lucide-react";
import type { ReactNode } from "react";
import { Button } from "@/components/ui/button";

/**
 * The pager of a log read in pages from the oldest line (the node syslog, the
 * firewall log, the Ceph log): the range text on the left, and on the right
 * the jumps to the oldest and the newest lines with a step each way. The
 * caller decides what each button may do, from the line numbers the server sent.
 */
export function LogPager({
  text,
  labels,
  canPrevious,
  canNext,
  canNewest,
  busy,
  onOldest,
  onPrevious,
  onNext,
  onNewest,
}: {
  text: ReactNode;
  labels: { oldest: string; previous: string; next: string; newest: string };
  canPrevious: boolean;
  canNext: boolean;
  canNewest: boolean;
  busy: boolean;
  onOldest: () => void;
  onPrevious: () => void;
  onNext: () => void;
  onNewest: () => void;
}) {
  const steps = [
    {
      label: labels.oldest,
      Icon: ChevronsLeft,
      on: canPrevious,
      run: onOldest,
    },
    {
      label: labels.previous,
      Icon: ChevronLeft,
      on: canPrevious,
      run: onPrevious,
    },
    { label: labels.next, Icon: ChevronRight, on: canNext, run: onNext },
    { label: labels.newest, Icon: ChevronsRight, on: canNewest, run: onNewest },
  ];
  return (
    <div className="flex flex-wrap items-center justify-between gap-2 px-[18px] py-3">
      <span className="text-[12.5px] text-muted-foreground">{text}</span>
      <div className="flex items-center gap-1">
        {steps.map(({ label, Icon, on, run }) => (
          <Button
            key={label}
            aria-label={label}
            variant="ghost"
            size="icon"
            className="h-7 w-7"
            disabled={!on || busy}
            onClick={run}
          >
            <Icon className="h-4 w-4" />
          </Button>
        ))}
      </div>
    </div>
  );
}
