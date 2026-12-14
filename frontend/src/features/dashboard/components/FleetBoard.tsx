import { useId } from "react";
import { Link } from "react-router-dom";
import { useTranslation } from "react-i18next";
import { AlertTriangle, ChevronRight } from "lucide-react";
import { Card } from "@/components/ui/card";
import { StatusIcon } from "@/components/StatusIcon";
import { UsageBar } from "@/components/UsageBar";
import { usageLevel, USAGE_TEXT_CLASS } from "@/lib/usage-level";
import { cn } from "@/lib/utils";
import { formatBytes } from "@/lib/format";
import { visibleClusterIssues } from "@/lib/health-issues";
import { useFleetStore } from "@/stores/fleet-store";
import { useHealthDismissStore } from "@/stores/health-dismiss-store";
import { useHealthMuteStore } from "@/stores/health-mute-store";
import type { AggregatedMetrics } from "@/types/ws";
import type { DashboardData } from "../api/dashboard-queries";
import { useFitCellToContent } from "../hooks/useFitCellToContent";
import { buildFleet, type FleetCluster, type FleetNode } from "../lib/fleet";
import { GuestCells, GuestCellSwatch } from "./GuestCell";

/**
 * One column template for the header line, every cluster row and every node
 * row, so a cluster's load sits above its nodes'. It goes by the widget's own
 * width (the content is an @container), not the window's: a widget can be
 * narrow on a wide screen. Narrower than @4xl, each row stacks. The meters
 * give way before the last column does: it keeps room for a cluster's node
 * count, issues and storage on one line (ClusterRow).
 */
const COLUMNS =
  "@4xl:grid-cols-[9rem_minmax(6rem,11rem)_minmax(8rem,17rem)_minmax(26rem,1fr)]";

/**
 * A labelled utilisation bar and its reading. No reading yet draws an empty
 * track and a dash, never 0%.
 */
function Meter({
  label,
  percent,
  detail,
}: {
  label: string;
  percent: number | null;
  detail?: string | undefined;
}) {
  const clamped = percent === null ? null : Math.min(100, Math.max(0, percent));
  const level = usageLevel(clamped);
  return (
    <div className="flex items-center gap-2.5">
      {/* Named beside the bar on a phone, where there is no column header. */}
      <span className="w-12 shrink-0 text-xs text-muted-foreground @4xl:sr-only">
        {label}
      </span>
      <UsageBar percent={clamped} className="flex-1" />
      <span
        className={cn(
          "w-9 shrink-0 text-right text-xs",
          level === "ok" ? "text-muted-foreground" : USAGE_TEXT_CLASS[level],
        )}
      >
        {clamped === null ? "—" : `${String(Math.round(clamped))}%`}
      </span>
      {detail !== undefined && (
        <span className="hidden w-28 shrink-0 truncate text-xs text-muted-foreground @6xl:inline">
          {detail}
        </span>
      )}
    </div>
  );
}

function NodeRow({ node }: { node: FleetNode }) {
  const { t } = useTranslation("dashboard");
  return (
    <div
      className={cn(
        "grid grid-cols-2 items-center gap-x-6 gap-y-1.5 border-t py-2 @4xl:min-h-10 @4xl:py-1",
        COLUMNS,
      )}
    >
      <Link
        to={node.href}
        className="col-span-2 flex min-w-0 items-center gap-1.5 text-sm font-medium hover:underline @4xl:col-span-1"
      >
        {/* As wide as the cluster's chevron, so the names line up under it. */}
        <span className="grid w-6 shrink-0 place-items-center">
          <StatusIcon status={node.status} />
        </span>
        <span className="truncate">{node.name}</span>
      </Link>
      <Meter label={t("cpu")} percent={node.cpuPercent} />
      <Meter
        label={t("memory")}
        percent={node.memPercent}
        detail={
          node.memUsedBytes === null
            ? undefined
            : t("fleetMemoryOf", {
                used: formatBytes(node.memUsedBytes),
                total: formatBytes(node.memTotalBytes),
              })
        }
      />
      <GuestCells guests={node.guests} className="col-span-2 @4xl:col-span-1" />
    </div>
  );
}

/** How full a cluster's storage is; the total joins it where there is room. */
function StorageReading({
  cluster,
  className,
}: {
  cluster: FleetCluster;
  className: string;
}) {
  const { t } = useTranslation("dashboard");
  if (cluster.storagePercent === null) return null;
  const percent = Math.round(cluster.storagePercent);
  const full = t("fleetStorageOf", {
    percent,
    total: formatBytes(cluster.storageTotalBytes),
  });
  return (
    <span
      title={full}
      className={cn(
        "shrink-0 items-center gap-2.5 whitespace-nowrap text-sm text-muted-foreground",
        className,
      )}
    >
      {t("storage")}
      <UsageBar percent={cluster.storagePercent} className="w-16" />
      <span className="@7xl:hidden">{`${String(percent)}%`}</span>
      <span className="hidden @7xl:inline">{full}</span>
    </span>
  );
}

/**
 * A cluster's own line: its load in the node rows' columns, then what it holds
 * and how full its storage is. Healthy reads quiet; a node offline, an issue,
 * or (while the cluster is closed) a node past the amber line stands out.
 * Every part keeps to one line and truncates instead of wrapping, so a live
 * reading never changes the row's height, which would move the dashboard.
 */
function ClusterRow({
  cluster,
  issues,
  open,
  nodesId,
  onToggle,
}: {
  cluster: FleetCluster;
  issues: number;
  open: boolean;
  nodesId: string;
  onToggle: () => void;
}) {
  const { t } = useTranslation("dashboard");
  const allOnline = cluster.nodesOnline === cluster.nodeCount;
  const guests = [
    ...(cluster.vmCount > 0
      ? [t("fleetVmCount", { count: cluster.vmCount })]
      : []),
    ...(cluster.containerCount > 0
      ? [t("fleetContainerCount", { count: cluster.containerCount })]
      : []),
  ];
  const hot = open ? null : cluster.hotNode;
  const hotText =
    hot === null
      ? ""
      : t(hot.metric === "cpu" ? "fleetHotNodeCpu" : "fleetHotNodeMemory", {
          node: hot.name,
          percent: Math.round(hot.percent),
        }) +
        (hot.others > 0
          ? ` ${t("fleetHotNodesMore", { count: hot.others })}`
          : "");

  return (
    // The whole row opens and closes the cluster for a pointer; the chevron
    // is the control a keyboard and a screen reader reach. A click on a link
    // or a button, or one that ends a text selection, is left alone.
    <div
      onClick={(event) => {
        if (
          event.target instanceof Element &&
          event.target.closest("a, button") !== null
        ) {
          return;
        }
        if (window.getSelection()?.isCollapsed === false) return;
        onToggle();
      }}
      className={cn(
        "grid cursor-pointer grid-cols-2 items-center gap-x-6 gap-y-1.5 py-2 @4xl:min-h-[45px]",
        COLUMNS,
      )}
    >
      <div className="col-span-2 flex min-w-0 items-center gap-1.5 @4xl:col-span-1">
        <button
          type="button"
          aria-expanded={open}
          aria-controls={open ? nodesId : undefined}
          aria-label={t("fleetNodesOf", {
            cluster: cluster.name,
          })}
          onClick={onToggle}
          className="grid h-6 w-6 shrink-0 place-items-center rounded-md text-muted-foreground outline-hidden hover:bg-foreground/10 hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring"
        >
          <ChevronRight
            aria-hidden="true"
            className={cn("h-4 w-4 transition-transform", open && "rotate-90")}
          />
        </button>
        <Link
          to={cluster.href}
          // The version rides here: the row has no room for it.
          title={
            cluster.version === ""
              ? cluster.name
              : `${cluster.name}, PVE ${cluster.version}`
          }
          className="min-w-0 truncate text-base font-semibold tracking-tight [font-stretch:108%] hover:underline"
        >
          {cluster.name}
        </Link>
        {/* Stacked, the storage reading shares the name's line. */}
        <StorageReading
          cluster={cluster}
          className="ml-auto flex @4xl:hidden"
        />
      </div>
      <Meter label={t("cpu")} percent={cluster.cpuPercent} />
      <Meter
        label={t("memory")}
        percent={cluster.memPercent}
        detail={
          cluster.memUsedBytes === null
            ? undefined
            : t("fleetMemoryOf", {
                used: formatBytes(cluster.memUsedBytes),
                total: formatBytes(cluster.memTotalBytes),
              })
        }
      />
      <div className="col-span-2 flex min-w-0 items-center gap-x-3.5 text-sm @4xl:col-span-1">
        {allOnline ? (
          <span className="whitespace-nowrap text-muted-foreground">
            {t("fleetNodeCount", { count: cluster.nodeCount })}
          </span>
        ) : (
          <span className="whitespace-nowrap font-semibold text-red-700 dark:text-red-400">
            {t("fleetNodesOnline", {
              online: cluster.nodesOnline,
              count: cluster.nodeCount,
            })}
          </span>
        )}
        {/* Gives way first, so a hot node's name keeps its room. */}
        <span className="min-w-0 shrink-[3] truncate text-muted-foreground">
          {guests.length > 0 ? guests.join(", ") : t("fleetNoGuests")}
        </span>
        {issues > 0 && (
          <span className="flex shrink-0 items-center gap-1 whitespace-nowrap rounded-md bg-amber-500/15 px-1.5 py-0.5 text-xs font-semibold text-amber-700 dark:text-amber-400">
            <AlertTriangle className="h-3 w-3" aria-hidden="true" />
            {t("fleetIssueCount", { count: issues })}
          </span>
        )}
        {hot !== null && (
          <span
            title={hotText}
            className={cn(
              "min-w-0 truncate text-xs",
              USAGE_TEXT_CLASS[usageLevel(hot.percent)],
            )}
          >
            {hotText}
          </span>
        )}
        <StorageReading
          cluster={cluster}
          className="ml-auto hidden @4xl:flex"
        />
      </div>
    </div>
  );
}

interface FleetBoardProps {
  data: DashboardData;
  metrics: ReadonlyMap<string, AggregatedMetrics>;
}

/**
 * The estate at a glance: a row per cluster with its live load, which opens
 * to its nodes' load and one cell per guest, shaded by how busy it is. A lone
 * cluster starts open and several start closed, and each stays as the user
 * leaves it. On the dashboard grid the widget's cell fits what is open.
 */
export function FleetBoard({ data, metrics }: FleetBoardProps) {
  const { t } = useTranslation("dashboard");
  const fitRef = useFitCellToContent();
  const idBase = useId();
  const openChoices = useFleetStore((s) => s.open);
  const setOpen = useFleetStore((s) => s.setOpen);
  const dismissed = useHealthDismissStore((s) => s.dismissed);
  const mutedTypes = useHealthMuteStore((s) => s.mutedTypes);
  const dismissedSet = new Set(dismissed);
  const mutedSet = new Set(mutedTypes);
  const fleet = buildFleet(
    data.clusters,
    data.nodesByCluster,
    data.vmsByCluster,
    metrics,
  );
  const issuesByCluster = new Map(
    data.clusters.map((s) => [
      s.cluster.id,
      visibleClusterIssues(
        s.cluster.id,
        s.cluster.issues ?? [],
        dismissedSet,
        mutedSet,
      ).length,
    ]),
  );
  const isOpen = (clusterId: string) =>
    openChoices[clusterId] ?? fleet.clusters.length === 1;
  // The legend explains the guest cells, so it shows only beside some.
  const anyOpen = fleet.clusters.some((c) => isOpen(c.id));

  return (
    // No border: the cell is fitted to the content's own height (see
    // useFitCellToContent), and a border would add to it unmeasured. No
    // scrollbar either: one shown while the cell grows would narrow the
    // content for a moment and rewrap it.
    <Card className="h-full overflow-y-auto border-0 [scrollbar-width:none]">
      <div ref={fitRef} className="@container">
        <div className="flex items-baseline gap-x-3 px-5 pb-2 pt-4">
          <h2 className="shrink-0 text-[15px] font-semibold leading-[22px]">
            {t("fleet")}
          </h2>
          <span className="min-w-0 truncate text-sm text-muted-foreground">
            {[
              t("fleetNodeCount", { count: fleet.nodeCount }),
              t("fleetGuestCount", { count: fleet.guestCount }),
              t("fleetRunningCount", { count: fleet.guestsRunning }),
            ].join(", ")}
          </span>
          {anyOpen && (
            <div
              aria-hidden="true"
              className="ml-auto hidden shrink-0 items-center gap-3.5 text-xs text-muted-foreground @4xl:flex"
            >
              <span className="flex items-center gap-1.5">
                {t("fleetLegendCpu")}: {t("fleetLegendIdle")}
                <span className="flex gap-0.5">
                  {([1, 2, 3, 4] as const).map((level) => (
                    <GuestCellSwatch key={level} load={level} />
                  ))}
                </span>
                {t("fleetLegendBusy")}
              </span>
              <span className="flex items-center gap-1.5">
                <GuestCellSwatch />
                {t("fleetLegendStopped")}
              </span>
              <span className="flex items-center gap-1.5">
                <GuestCellSwatch load={2} container />
                {t("fleetLegendContainer")}
              </span>
            </div>
          )}
        </div>

        <div className="px-5 pb-1">
          <div
            aria-hidden="true"
            className={cn(
              "hidden gap-x-6 pb-1.5 text-xs text-muted-foreground @4xl:grid",
              COLUMNS,
            )}
          >
            <span>{t("fleetColName")}</span>
            <span>{t("cpu")}</span>
            <span>{t("memory")}</span>
            <span>{t("fleetColGuests")}</span>
          </div>

          {fleet.clusters.map((cluster) => {
            const open = isOpen(cluster.id);
            const nodesId = `${idBase}-${cluster.id}`;
            return (
              <section key={cluster.id} className="border-t border-input">
                <ClusterRow
                  cluster={cluster}
                  issues={issuesByCluster.get(cluster.id) ?? 0}
                  open={open}
                  nodesId={nodesId}
                  onToggle={() => {
                    setOpen(cluster.id, !open);
                  }}
                />
                {open && (
                  <div id={nodesId} className="pb-2">
                    {cluster.nodes.map((node) => (
                      <NodeRow key={node.id} node={node} />
                    ))}
                  </div>
                )}
              </section>
            );
          })}
        </div>
      </div>
    </Card>
  );
}
