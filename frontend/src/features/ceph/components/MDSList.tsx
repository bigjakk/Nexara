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
import { useMediaQuery } from "@/hooks/useIsMobile";
import { usePermissions } from "@/hooks/usePermissions";
import { cn } from "@/lib/utils";
import { cephVersion } from "../lib/ceph-version";
import type { CephMDS } from "../types/ceph";
import { CephDaemonState } from "./CephDaemonState";
import { CephBulkRestartButton } from "./CephBulkRestartDialog";
import { CephServiceCreateButton } from "./CephServiceCreateDialog";
import { CephServiceMenu } from "./CephServiceMenu";

/** The columns that fold below md. */
const MID = "hidden md:table-cell";

/** The Ceph metadata servers, each with Start, Stop, Restart and its log. */
export function MDSList({
  servers,
  clusterId,
}: {
  servers: CephMDS[];
  clusterId: string;
}) {
  const { t } = useTranslation("ceph");
  const { canManage } = usePermissions();
  const mid = useMediaQuery("(min-width: 48rem)");
  const hasMenu = canManage("ceph") || canManage("node");
  return (
    <Panel
      flush
      title={t("services.mds")}
      actions={
        <>
          <CephServiceCreateButton
            clusterId={clusterId}
            kind="mds"
            existing={servers.map((d) => d.name)}
          />
          <CephBulkRestartButton clusterId={clusterId} type="mds" />
        </>
      }
      aside={
        servers.length === 0
          ? undefined
          : t("services.countMDS", { count: servers.length })
      }
    >
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>Name</TableHead>
            <TableHead>{t("host")}</TableHead>
            <TableHead>{t("monStatus")}</TableHead>
            <TableHead className={MID}>{t("services.cephFS")}</TableHead>
            <TableHead className={cn(MID, "text-right")}>{t("rank")}</TableHead>
            <TableHead className={MID}>{t("address")}</TableHead>
            <TableHead className={MID}>{t("osdVersion")}</TableHead>
            {hasMenu && <TableHead className="w-12" />}
          </TableRow>
        </TableHeader>
        <TableBody>
          {servers.map((mds) => (
            <TableRow key={mds.name}>
              <TableCell className="font-medium">{mds.name}</TableCell>
              <TableCell>{mds.host}</TableCell>
              <TableCell>
                <CephDaemonState state={mds.state} />
                {mds.standby_replay && (
                  <span className="ml-2 text-xs text-muted-foreground">
                    {t("services.mdsStandbyReplay")}
                  </span>
                )}
              </TableCell>
              <TableCell className={MID}>{mds.fs_name ?? "—"}</TableCell>
              <TableCell
                className={cn(MID, "text-right font-mono tabular-nums")}
              >
                {mds.rank === undefined ? "—" : mds.rank}
              </TableCell>
              <TableCell className={cn(MID, "font-mono text-[12.5px]")}>
                {mds.addr}
              </TableCell>
              <TableCell className={MID}>{cephVersion(mds) ?? "—"}</TableCell>
              {hasMenu && (
                <TableCell className="text-right">
                  <CephServiceMenu
                    clusterId={clusterId}
                    kind="mds"
                    name={mds.name}
                    host={mds.host}
                    state={mds.state}
                  />
                </TableCell>
              )}
            </TableRow>
          ))}
          {servers.length === 0 && (
            <TableRow className="hover:bg-transparent">
              <TableCell
                colSpan={(mid ? 7 : 3) + (hasMenu ? 1 : 0)}
                className="py-8 text-center text-muted-foreground"
              >
                {t("services.noMDS")}
              </TableCell>
            </TableRow>
          )}
        </TableBody>
      </Table>
    </Panel>
  );
}
