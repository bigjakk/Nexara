import { Suspense, useMemo } from "react";
import { useTranslation } from "react-i18next";
import { useSearchParams } from "react-router-dom";
import { Skeleton } from "@/components/ui/skeleton";
import { SectionNav, type SectionNavGroup } from "@/components/page/SectionNav";
import { PBS_SERVER_TABS, PBS_TAB_GROUPS } from "../tabs";
import { visibleEntries } from "../lib/visible";
import type { PBSServerCan } from "../hooks/usePBSServerCan";

/** The tab the page opens, and the one an unknown ?tab= falls back to. */
const DEFAULT_TAB = "dashboard";

/**
 * The server page's tabs: the visible entries of tabs.ts in the shared
 * grouped list, with the chosen tab's component under it. An unknown ?tab=
 * opens the Dashboard, or the first tab there is where the Dashboard is hidden.
 */
export function PBSServerTabs({
  pbsId,
  can,
  version,
}: {
  pbsId: string;
  can: PBSServerCan;
  version: string;
}) {
  const { t } = useTranslation();
  const [searchParams, setSearchParams] = useSearchParams();
  const tabs = useMemo(
    () => visibleEntries(PBS_SERVER_TABS, can, version),
    [can, version],
  );
  const groups = useMemo<SectionNavGroup<string>[]>(
    () =>
      PBS_TAB_GROUPS.map((group) => ({
        label: t(`pbs-server:groups.${group}`),
        items: tabs
          .filter((tab) => tab.group === group)
          .map((tab) => ({ value: tab.id, label: t(tab.labelKey) })),
      })).filter((group) => group.items.length > 0),
    [tabs, t],
  );
  // Group order decides the first tab; within a group, `order` did.
  const ordered = PBS_TAB_GROUPS.flatMap((group) =>
    tabs.filter((tab) => tab.group === group),
  );
  const requested = searchParams.get("tab") ?? DEFAULT_TAB;
  const current =
    ordered.find((tab) => tab.id === requested) ??
    ordered.find((tab) => tab.id === DEFAULT_TAB) ??
    ordered[0];
  if (current === undefined) return null;
  const Tab = current.component;

  return (
    <SectionNav
      groups={groups}
      value={current.id}
      hrefFor={(value) => `?tab=${value}`}
      onSelect={(value) => {
        setSearchParams(
          (prev) => {
            const next = new URLSearchParams(prev);
            next.set("tab", value);
            return next;
          },
          { replace: true },
        );
      }}
      navLabel={t("pbs-server:frame.sections")}
      selectLabel={t("pbs-server:frame.section")}
    >
      <Suspense fallback={<Skeleton className="h-64 w-full rounded-[10px]" />}>
        <Tab pbsId={pbsId} />
      </Suspense>
    </SectionNav>
  );
}
