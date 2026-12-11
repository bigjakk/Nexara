import { Suspense, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { Input } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";
import { cn } from "@/lib/utils";
import { usePBSVersion } from "@/features/backup/lib/pbs-version";
import { PBS_DASHBOARD_CARDS } from "./dashboard-cards";
import { usePBSServerCan } from "./hooks/usePBSServerCan";
import { visibleEntries } from "./lib/visible";
import {
  SUMMARY_DAYS_MAX,
  SUMMARY_DAYS_MIN,
  setSummaryDays,
  useSummaryDays,
  validDays,
} from "./status/days-store";

/** The days the Task Summary and Longest Tasks cover: PBS's "Days to show". */
function DaysToShow() {
  const { t } = useTranslation("pbs-server");
  const days = useSummaryDays();
  // What the field shows while it is typed in: emptied, or part way to a valid
  // number, it is not yet a setting; the stored days come back on blur.
  const [draft, setDraft] = useState<string | null>(null);
  return (
    <label className="flex items-center justify-end gap-2 text-sm text-muted-foreground lg:col-span-2">
      {t("dashboard.daysToShow")}
      <Input
        type="number"
        inputMode="numeric"
        min={SUMMARY_DAYS_MIN}
        max={SUMMARY_DAYS_MAX}
        value={draft ?? days}
        onChange={(e) => {
          setDraft(e.target.value);
          const next = validDays(e.target.value);
          if (next !== null) setSummaryDays(next);
        }}
        onBlur={() => {
          setDraft(null);
        }}
        className="h-8 w-20"
      />
    </label>
  );
}

/** The server's Dashboard: the cards of dashboard-cards.ts, two to a row from lg up. */
export function DashboardTab({ pbsId }: { pbsId: string }) {
  const can = usePBSServerCan(pbsId);
  const version = usePBSVersion(pbsId);
  const cards = useMemo(
    () => visibleEntries(PBS_DASHBOARD_CARDS, can, version),
    [can, version],
  );
  const summarized = cards.some(
    (card) => card.id === "task-summary" || card.id === "longest-tasks",
  );
  return (
    <div className="grid gap-4 lg:grid-cols-2">
      {summarized && <DaysToShow />}
      {cards.map(({ id, span, component: Card }) => (
        <div
          key={id}
          className={cn("min-w-0", span === "full" && "lg:col-span-2")}
        >
          <Suspense fallback={<Skeleton className="h-40 w-full" />}>
            <Card pbsId={pbsId} />
          </Suspense>
        </div>
      ))}
    </div>
  );
}
