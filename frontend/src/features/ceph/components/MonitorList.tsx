import { useTranslation } from "react-i18next";
import { Panel } from "@/components/page/Panel";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { ClusterHistoryButton } from "@/features/history/components/ClusterHistoryButton";
import { clusterHistories } from "@/features/history/lib/cluster-histories";
import { useMediaQuery } from "@/hooks/useIsMobile";
import { usePermissions } from "@/hooks/usePermissions";
import { cn } from "@/lib/utils";
import { cephVersion } from "../lib/ceph-version";
import type { CephMon } from "../types/ceph";
import { CephBulkRestartButton } from "./CephBulkRestartDialog";
import { CephServiceCreateButton } from "./CephServiceCreateDialog";
import { CephServiceMenu } from "./CephServiceMenu";

/** The columns that fold below md. */
const MID = "hidden md:table-cell";

interface MonitorListProps {
  monitors: CephMon[];
  clusterId: string;
}

export function MonitorList({ monitors, clusterId }: MonitorListProps) {
  const { t } = useTranslation("ceph");
  // Tailwind's md, for the empty row that spans the live columns.
  const mid = useMediaQuery("(min-width: 48rem)");
  const { canManage } = usePermissions();
  const hasMenu = canManage("ceph") || canManage("node");
  return (
    <Panel
      flush
      title="Monitors"
      actions={
        <>
          <CephServiceCreateButton
            clusterId={clusterId}
            kind="monitors"
            existing={monitors.map((d) => d.name)}
          />
          <CephBulkRestartButton clusterId={clusterId} type="mon" />
        </>
      }
      aside={
        monitors.length === 0
          ? undefined
          : monitors.length === 1
            ? "1 monitor"
            : `${String(monitors.length)} monitors`
      }
    >
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>Name</TableHead>
            <TableHead>Host</TableHead>
            <TableHead>{t("monStatus")}</TableHead>
            <TableHead className={MID}>Address</TableHead>
            <TableHead className={MID}>{t("osdVersion")}</TableHead>
            <TableHead className="text-right">Rank</TableHead>
            {hasMenu && <TableHead className="w-12" />}
          </TableRow>
        </TableHeader>
        <TableBody>
          {monitors.map((mon) => (
            <TableRow key={mon.name}>
              <TableCell>
                <div className="flex items-center gap-2">
                  <span className="font-medium">{mon.name}</span>
                  <ClusterHistoryButton
                    history={clusterHistories.cephMonitor(clusterId, mon.name)}
                    title={mon.name}
                  />
                </div>
              </TableCell>
              <TableCell>{mon.host}</TableCell>
              <TableCell>
                <MonitorState mon={mon} />
              </TableCell>
              <TableCell className={cn(MID, "font-mono text-[12.5px]")}>
                {mon.addr}
              </TableCell>
              <TableCell className={MID}>{cephVersion(mon) ?? "—"}</TableCell>
              <TableCell className="text-right font-mono tabular-nums">
                {mon.rank}
              </TableCell>
              {hasMenu && (
                <TableCell className="text-right">
                  <CephServiceMenu
                    clusterId={clusterId}
                    kind="monitors"
                    name={mon.name}
                    host={mon.host}
                    state={mon.state}
                  />
                </TableCell>
              )}
            </TableRow>
          ))}
          {monitors.length === 0 && (
            <TableRow className="hover:bg-transparent">
              <TableCell
                colSpan={(mid ? 6 : 4) + (hasMenu ? 1 : 0)}
                className="py-8 text-center text-muted-foreground"
              >
                No monitors found.
              </TableCell>
            </TableRow>
          )}
        </TableBody>
      </Table>
    </Panel>
  );
}

/**
 * Proxmox's monitor state, with its quorum: running in the quorum is the
 * quiet state, stopped is red, unknown (no access to Ceph) is muted.
 */
function MonitorState({ mon }: { mon: CephMon }) {
  const { t } = useTranslation("ceph");
  const stopped = !mon.quorum && mon.state === "stopped";
  const unknown =
    !mon.quorum && mon.state !== "stopped" && mon.state !== "running";
  return (
    <span
      className={cn(
        "inline-flex items-center gap-2 whitespace-nowrap",
        stopped && "font-semibold text-red-700 dark:text-red-400",
        unknown && "text-muted-foreground",
      )}
    >
      <span
        aria-hidden="true"
        className={cn(
          "h-2 w-2 shrink-0 rounded-full",
          stopped
            ? "bg-red-500"
            : unknown
              ? "bg-muted-foreground/40"
              : "bg-emerald-500",
        )}
      />
      {mon.quorum
        ? t("monInQuorum")
        : stopped
          ? t("monStopped")
          : unknown
            ? t("monUnknown")
            : t("monRunning")}
    </span>
  );
}
