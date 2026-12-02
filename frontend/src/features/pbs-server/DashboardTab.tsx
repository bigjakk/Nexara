import { Suspense, useMemo } from "react";
import { Skeleton } from "@/components/ui/skeleton";
import { cn } from "@/lib/utils";
import { usePBSVersion } from "@/features/backup/lib/pbs-version";
import { PBS_DASHBOARD_CARDS } from "./dashboard-cards";
import { usePBSServerCan } from "./hooks/usePBSServerCan";
import { visibleEntries } from "./lib/visible";

/** The server's Dashboard: the cards of dashboard-cards.ts, two to a row from lg up. */
export function DashboardTab({ pbsId }: { pbsId: string }) {
  const can = usePBSServerCan(pbsId);
  const version = usePBSVersion(pbsId);
  const cards = useMemo(
    () => visibleEntries(PBS_DASHBOARD_CARDS, can, version),
    [can, version],
  );
  return (
    <div className="grid gap-4 lg:grid-cols-2">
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
