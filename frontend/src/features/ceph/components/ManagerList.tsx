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
import type { CephMgr } from "../types/ceph";
import { CephDaemonState } from "./CephDaemonState";
import { CephBulkRestartButton } from "./CephBulkRestartDialog";
import { CephServiceCreateButton } from "./CephServiceCreateDialog";
import { CephServiceMenu } from "./CephServiceMenu";

/** The columns that fold below md. */
const MID = "hidden md:table-cell";

/** The Ceph managers, each with Start, Stop, Restart and its log. */
export function ManagerList({
  managers,
  clusterId,
}: {
  managers: CephMgr[];
  clusterId: string;
}) {
  const { t } = useTranslation("ceph");
  const { canManage } = usePermissions();
  const mid = useMediaQuery("(min-width: 48rem)");
  const hasMenu = canManage("ceph") || canManage("node");
  return (
    <Panel
      flush
      title={t("services.managers")}
      actions={
        <>
          <CephServiceCreateButton
            clusterId={clusterId}
            kind="managers"
            existing={managers.map((d) => d.name)}
          />
          <CephBulkRestartButton clusterId={clusterId} type="mgr" />
        </>
      }
      aside={
        managers.length === 0
          ? undefined
          : t("services.countManagers", { count: managers.length })
      }
    >
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>Name</TableHead>
            <TableHead>{t("host")}</TableHead>
            <TableHead>{t("monStatus")}</TableHead>
            <TableHead className={MID}>{t("address")}</TableHead>
            <TableHead className={MID}>{t("osdVersion")}</TableHead>
            {hasMenu && <TableHead className="w-12" />}
          </TableRow>
        </TableHeader>
        <TableBody>
          {managers.map((mgr) => (
            <TableRow key={mgr.name}>
              <TableCell className="font-medium">{mgr.name}</TableCell>
              <TableCell>{mgr.host}</TableCell>
              <TableCell>
                <CephDaemonState state={mgr.state} />
              </TableCell>
              <TableCell className={cn(MID, "font-mono text-[12.5px]")}>
                {mgr.addr}
              </TableCell>
              <TableCell className={MID}>{cephVersion(mgr) ?? "—"}</TableCell>
              {hasMenu && (
                <TableCell className="text-right">
                  <CephServiceMenu
                    clusterId={clusterId}
                    kind="managers"
                    name={mgr.name}
                    host={mgr.host}
                    state={mgr.state}
                  />
                </TableCell>
              )}
            </TableRow>
          ))}
          {managers.length === 0 && (
            <TableRow className="hover:bg-transparent">
              <TableCell
                colSpan={(mid ? 5 : 3) + (hasMenu ? 1 : 0)}
                className="py-8 text-center text-muted-foreground"
              >
                {t("services.noManagers")}
              </TableCell>
            </TableRow>
          )}
        </TableBody>
      </Table>
    </Panel>
  );
}
