import { Fragment, useState } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import { DetailField } from "@/components/DetailField";
import { ExpandedDetailRow } from "@/components/ExpandedDetailRow";
import { DefGrid, Panel } from "@/components/page/Panel";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import {
  ChevronDown,
  ChevronRight,
  CircleArrowUp,
  MoreHorizontal,
  Play,
  Square,
  RotateCw,
  LogIn,
  LogOut,
  ScanSearch,
  Search,
} from "lucide-react";
import { useExpandedRows } from "@/hooks/useExpandedRows";
import { useMediaQuery } from "@/hooks/useIsMobile";
import { usePermissions } from "@/hooks/usePermissions";
import { formatBytes } from "@/lib/format";
import { ClusterHistoryButton } from "@/features/history/components/ClusterHistoryButton";
import { clusterHistories } from "@/features/history/lib/cluster-histories";
import { cn } from "@/lib/utils";
import { cephVersion, compareCephVersions } from "../lib/ceph-version";
import { CephGlobalFlagsDialog } from "./CephGlobalFlagsDialog";
import { CephBulkRestartButton } from "./CephBulkRestartDialog";
import { OSDActionDialog } from "./OSDActionDialog";
import { OSDDetailsDialog } from "./OSDDetailsDialog";
import { OSDScrubDialog } from "./OSDScrubDialog";
import { OSDGrid } from "./OSDGrid";
import type { CephOSD, CephOSDAction } from "../types/ceph";

/** The columns that fold below lg, and below md. */
const WIDE = "hidden lg:table-cell";
const MID = "hidden md:table-cell";
const WIDE_COLUMNS = 7;

interface OSDTableProps {
  osds: CephOSD[];
  clusterId: string;
}

export function OSDTable({ osds, clusterId }: OSDTableProps) {
  const { t } = useTranslation("ceph");
  const { canManage, canView } = usePermissions();
  const [pending, setPending] = useState<{
    osd: CephOSD;
    action: CephOSDAction;
  } | null>(null);
  const [scrubbing, setScrubbing] = useState<{
    osd: CephOSD;
    deep: boolean;
  } | null>(null);
  const [detailsOf, setDetailsOf] = useState<CephOSD | null>(null);
  const [flagsOpen, setFlagsOpen] = useState(false);
  const { expanded, toggle } = useExpandedRows();
  // Tailwind's lg and md, for the rows that span the live columns.
  const wide = useMediaQuery("(min-width: 64rem)");
  const mid = useMediaQuery("(min-width: 48rem)");

  const canManageCeph = canManage("ceph");
  const canViewCeph = canView("ceph");
  const sorted = [...osds].sort((a, b) => a.id - b.id);
  const columnCount =
    6 + (mid ? 1 : 0) + (wide ? WIDE_COLUMNS : 0) + (canManageCeph ? 1 : 0);
  // The newest version listed, on a host or an OSD: an OSD behind it is marked.
  const newest = sorted
    .flatMap((o) => [cephVersion(o), o.host_version])
    .reduce<string | undefined>(
      (max, v) =>
        v === undefined ||
        v === "" ||
        (max !== undefined && compareCephVersions(v, max) <= 0)
          ? max
          : v,
      undefined,
    );
  const upCount = sorted.filter((o) => o.up === 1).length;
  const inCount = sorted.filter((o) => o.in === 1).length;
  const downCount = sorted.length - upCount;
  const outCount = sorted.length - inCount;

  return (
    <>
      <Panel
        flush
        title="OSDs"
        actions={
          <>
            <CephBulkRestartButton clusterId={clusterId} type="osd" />
            <Button
              variant="outline"
              size="sm"
              onClick={() => {
                setFlagsOpen(true);
              }}
            >
              {t("flags.button")}
            </Button>
          </>
        }
        aside={
          sorted.length === 0 ? undefined : (
            <>
              {`${String(upCount)} of ${String(sorted.length)} up, ${String(inCount)} in`}
              {downCount > 0 && (
                <span className="ml-2 font-semibold text-red-700 dark:text-red-400">
                  {`${String(downCount)} down`}
                </span>
              )}
              {outCount > 0 && (
                <span className="ml-2 font-semibold text-amber-700 dark:text-amber-400">
                  {`${String(outCount)} out`}
                </span>
              )}
            </>
          )
        }
      >
        {sorted.length > 0 && (
          <div className="px-[18px] pb-4">
            <OSDGrid osds={sorted} />
          </div>
        )}
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead className="w-0 pr-0">
                <span className="sr-only">{t("osdDetails")}</span>
              </TableHead>
              <TableHead>ID</TableHead>
              <TableHead>Name</TableHead>
              <TableHead>Host</TableHead>
              <TableHead className={WIDE}>{t("osdClass")}</TableHead>
              <TableHead className={WIDE}>{t("osdType")}</TableHead>
              <TableHead>State</TableHead>
              <TableHead className={WIDE}>{t("osdVersion")}</TableHead>
              <TableHead className="text-right">CRUSH weight</TableHead>
              <TableHead className={cn(WIDE, "text-right")}>
                {t("osdReweight")}
              </TableHead>
              <TableHead className={cn(WIDE, "text-right")}>
                {t("osdUsed")}
              </TableHead>
              <TableHead className={cn(WIDE, "text-right")}>
                {t("osdTotal")}
              </TableHead>
              <TableHead className={cn(WIDE, "text-right")}>
                {t("osdLatency")}
              </TableHead>
              <TableHead className={cn(MID, "text-right")}>
                {t("osdPGs")}
              </TableHead>
              {canManageCeph && (
                <TableHead className="w-0">
                  <span className="sr-only">Actions</span>
                </TableHead>
              )}
            </TableRow>
          </TableHeader>
          <TableBody>
            {sorted.map((osd) => {
              const key = String(osd.id);
              const isOpen = expanded.has(key);
              const name = osd.name || `osd.${key}`;
              return (
                <Fragment key={osd.id}>
                  <TableRow>
                    <TableCell className="py-1 pr-0">
                      <Button
                        variant="ghost"
                        size="icon"
                        className="h-7 w-7 text-muted-foreground"
                        aria-expanded={isOpen}
                        aria-label={t("osdDevicesOf", { name })}
                        onClick={() => {
                          toggle(key);
                        }}
                      >
                        {isOpen ? (
                          <ChevronDown className="h-4 w-4" />
                        ) : (
                          <ChevronRight className="h-4 w-4" />
                        )}
                      </Button>
                    </TableCell>
                    <TableCell className="font-mono tabular-nums">
                      {osd.id}
                      <ClusterHistoryButton
                        history={clusterHistories.cephOsd(clusterId, osd.id)}
                        title={name}
                      />
                    </TableCell>
                    <TableCell className="font-medium">{osd.name}</TableCell>
                    <TableCell>{osd.host}</TableCell>
                    <TableCell className={WIDE}>
                      {osd.device_class ?? "—"}
                    </TableCell>
                    <TableCell className={WIDE}>{osd.osdtype ?? "—"}</TableCell>
                    <TableCell>
                      <OSDState osd={osd} />
                    </TableCell>
                    <TableCell className={WIDE}>
                      <OSDVersion osd={osd} newest={newest} />
                    </TableCell>
                    <TableCell className="text-right font-mono tabular-nums">
                      {osd.crush_weight.toFixed(4)}
                    </TableCell>
                    <TableCell
                      className={cn(WIDE, "text-right font-mono tabular-nums")}
                    >
                      {osd.reweight?.toFixed(4) ?? "—"}
                    </TableCell>
                    <TableCell
                      className={cn(WIDE, "text-right font-mono tabular-nums")}
                    >
                      {osd.percent_used === undefined
                        ? "—"
                        : `${osd.percent_used.toFixed(2)}%`}
                    </TableCell>
                    <TableCell
                      className={cn(
                        WIDE,
                        "whitespace-nowrap text-right font-mono tabular-nums",
                      )}
                    >
                      {osd.total_space === undefined
                        ? "—"
                        : formatBytes(osd.total_space)}
                    </TableCell>
                    <TableCell
                      className={cn(
                        WIDE,
                        "whitespace-nowrap text-right font-mono tabular-nums",
                      )}
                    >
                      {osd.apply_latency_ms === undefined ||
                      osd.commit_latency_ms === undefined
                        ? "—"
                        : `${String(osd.apply_latency_ms)} / ${String(osd.commit_latency_ms)}`}
                    </TableCell>
                    <TableCell
                      className={cn(MID, "text-right font-mono tabular-nums")}
                    >
                      {osd.pgs ?? "—"}
                    </TableCell>
                    {canManageCeph && (
                      <TableCell className="py-1 text-right">
                        <OSDActionsMenu
                          osd={osd}
                          onSelect={(action) => {
                            setPending({ osd, action });
                          }}
                          onScrub={(deep) => {
                            setScrubbing({ osd, deep });
                          }}
                        />
                      </TableCell>
                    )}
                  </TableRow>
                  {isOpen && (
                    <ExpandedDetailRow colSpan={columnCount}>
                      <DefGrid>
                        <DetailField
                          label={t("bluestoreDevice")}
                          variant="mono"
                        >
                          {osd.blfsdev ?? "—"}
                        </DetailField>
                        <DetailField label={t("dbDevice")} variant="mono">
                          {osd.dbdev ?? "—"}
                        </DetailField>
                        <DetailField label={t("walDevice")} variant="mono">
                          {osd.waldev ??
                            (osd.osdtype === "bluestore"
                              ? t("notApplicable")
                              : "—")}
                        </DetailField>
                      </DefGrid>
                      {canViewCeph && (
                        <Button
                          variant="outline"
                          size="sm"
                          className="mt-3"
                          onClick={() => {
                            setDetailsOf(osd);
                          }}
                        >
                          {t("osdDetails")}
                        </Button>
                      )}
                    </ExpandedDetailRow>
                  )}
                </Fragment>
              );
            })}
            {sorted.length === 0 && (
              <TableRow className="hover:bg-transparent">
                <TableCell
                  colSpan={columnCount}
                  className="py-8 text-center text-muted-foreground"
                >
                  No OSDs found.
                </TableCell>
              </TableRow>
            )}
          </TableBody>
        </Table>
      </Panel>

      {flagsOpen && (
        <CephGlobalFlagsDialog
          clusterId={clusterId}
          onClose={() => {
            setFlagsOpen(false);
          }}
        />
      )}
      {detailsOf !== null && (
        <OSDDetailsDialog
          clusterId={clusterId}
          osdId={detailsOf.id}
          name={detailsOf.name || `osd.${String(detailsOf.id)}`}
          onClose={() => {
            setDetailsOf(null);
          }}
        />
      )}
      {scrubbing !== null && (
        <OSDScrubDialog
          clusterId={clusterId}
          osdId={scrubbing.osd.id}
          name={scrubbing.osd.name || `osd.${String(scrubbing.osd.id)}`}
          deep={scrubbing.deep}
          onClose={() => {
            setScrubbing(null);
          }}
        />
      )}
      <OSDActionDialog
        clusterId={clusterId}
        osd={pending?.osd ?? null}
        action={pending?.action ?? null}
        onClose={() => {
          setPending(null);
        }}
      />
    </>
  );
}

/**
 * The version an OSD runs, marked when it is behind the newest listed, with
 * whether its host has that version installed (Proxmox's ceph/OSD.js).
 */
function OSDVersion({
  osd,
  newest,
}: {
  osd: CephOSD;
  newest: string | undefined;
}) {
  const { t } = useTranslation("ceph");
  const version = cephVersion(osd);
  if (version === undefined) return "—";
  if (newest === undefined || compareCephVersions(version, newest) >= 0)
    return version;
  const hint =
    osd.host_version !== undefined &&
    compareCephVersions(osd.host_version, newest) === 0
      ? t("osdVersionRestart")
      : t("osdVersionUpgrade");
  return (
    <span
      className="inline-flex items-center gap-1.5 text-amber-700 dark:text-amber-400"
      title={hint}
    >
      <CircleArrowUp aria-hidden="true" className="h-3.5 w-3.5 shrink-0" />
      {version}
      <span className="sr-only">{hint}</span>
    </span>
  );
}

/** Up and in is the quiet state; down is red and out is amber. */
function OSDState({ osd }: { osd: CephOSD }) {
  const isUp = osd.up === 1;
  const isIn = osd.in === 1;
  return (
    <span
      className={cn(
        "inline-flex items-center gap-2 whitespace-nowrap",
        !isUp
          ? "font-semibold text-red-700 dark:text-red-400"
          : !isIn && "font-semibold text-amber-700 dark:text-amber-400",
      )}
    >
      <span
        aria-hidden="true"
        className={cn(
          "h-2 w-2 shrink-0 rounded-full",
          !isUp ? "bg-red-500" : !isIn ? "bg-amber-500" : "bg-emerald-500",
        )}
      />
      {`${isUp ? "Up" : "Down"}, ${isIn ? "in" : "out"}`}
    </span>
  );
}

function OSDActionsMenu({
  osd,
  onSelect,
  onScrub,
}: {
  osd: CephOSD;
  onSelect: (action: CephOSDAction) => void;
  onScrub: (deep: boolean) => void;
}) {
  const { t } = useTranslation("ceph");
  const isUp = osd.up === 1;
  const isIn = osd.in === 1;

  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button variant="ghost" size="icon" className="h-8 w-8">
          <MoreHorizontal className="h-4 w-4" />
          <span className="sr-only">
            Actions for {osd.name || `osd.${String(osd.id)}`}
          </span>
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end">
        {isIn ? (
          <DropdownMenuItem
            onSelect={() => {
              onSelect("out");
            }}
          >
            <LogOut className="mr-2 h-4 w-4" />
            Mark out
          </DropdownMenuItem>
        ) : (
          <DropdownMenuItem
            onSelect={() => {
              onSelect("in");
            }}
          >
            <LogIn className="mr-2 h-4 w-4" />
            Mark in
          </DropdownMenuItem>
        )}
        <DropdownMenuSeparator />
        {isUp ? (
          <DropdownMenuItem
            onSelect={() => {
              onSelect("stop");
            }}
          >
            <Square className="mr-2 h-4 w-4" />
            Stop daemon
          </DropdownMenuItem>
        ) : (
          <DropdownMenuItem
            onSelect={() => {
              onSelect("start");
            }}
          >
            <Play className="mr-2 h-4 w-4" />
            Start daemon
          </DropdownMenuItem>
        )}
        <DropdownMenuItem
          onSelect={() => {
            onSelect("restart");
          }}
        >
          <RotateCw className="mr-2 h-4 w-4" />
          Restart daemon
        </DropdownMenuItem>
        <DropdownMenuSeparator />
        <DropdownMenuItem
          onSelect={() => {
            onScrub(false);
          }}
        >
          <Search className="mr-2 h-4 w-4" />
          {t("scrub.menu")}
        </DropdownMenuItem>
        <DropdownMenuItem
          onSelect={() => {
            onScrub(true);
          }}
        >
          <ScanSearch className="mr-2 h-4 w-4" />
          {t("scrub.deepMenu")}
        </DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
