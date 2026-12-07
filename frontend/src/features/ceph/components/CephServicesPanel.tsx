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
import { cn } from "@/lib/utils";
import { useCephMetadata } from "../api/ceph-queries";
import { buildServiceRows, type ServiceDaemon } from "../lib/ceph-services";
import type { CephStatus } from "../types/ceph";
import { CephVersionMark } from "./CephVersionMark";

/**
 * Proxmox's Services panel: per node its monitors, managers, metadata servers
 * and OSDs with their versions. It is a supplement to the status above it, so
 * a metadata read that fails or is still loading leaves it out.
 */
export function CephServicesPanel({
  clusterId,
  status,
}: {
  clusterId: string;
  status: CephStatus;
}) {
  const { t } = useTranslation("ceph");
  const { data } = useCephMetadata(clusterId);
  if (data === undefined) return null;
  const { nodes } = buildServiceRows(data, status);
  if (nodes.length === 0) return null;

  return (
    <Panel flush title={t("servicesPanel.title")}>
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>{t("servicesPanel.node")}</TableHead>
            <TableHead>{t("servicesPanel.monitors")}</TableHead>
            <TableHead>{t("servicesPanel.managers")}</TableHead>
            <TableHead>{t("servicesPanel.mds")}</TableHead>
            <TableHead>{t("servicesPanel.osds")}</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {nodes.map((n) => (
            <TableRow key={n.node} className="align-top">
              <TableCell className="font-medium">{n.node}</TableCell>
              <TableCell>
                <Daemons daemons={n.mon} />
              </TableCell>
              <TableCell>
                <Daemons daemons={n.mgr} />
              </TableCell>
              <TableCell>
                <Daemons daemons={n.mds} />
              </TableCell>
              <TableCell>
                {n.osds.count === 0 ? (
                  "—"
                ) : (
                  <div>
                    <div>
                      {t("servicesPanel.osdCount", { count: n.osds.count })}
                    </div>
                    {n.osds.versions.map((v) => (
                      <div key={v.version ?? ""} className="text-[12.5px]">
                        <CephVersionMark version={v.version} lag={v.lag} />
                        {n.osds.versions.length > 1 && ` (${String(v.count)})`}
                      </div>
                    ))}
                  </div>
                )}
              </TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
    </Panel>
  );
}

function Daemons({ daemons }: { daemons: ServiceDaemon[] }) {
  const { t } = useTranslation("ceph");
  if (daemons.length === 0) return "—";
  return (
    <ul className="space-y-1">
      {daemons.map((d) => (
        <li key={d.name}>
          <span
            className={cn(
              "font-medium",
              d.detail === "outOfQuorum" && "text-red-700 dark:text-red-400",
            )}
          >
            {d.name}
          </span>{" "}
          <span className="text-muted-foreground">
            {d.detail === "rank" && d.rank !== undefined
              ? t("servicesPanel.rank", {
                  rank: d.rank.rank,
                  status: d.rank.status,
                })
              : t(`servicesPanel.${d.detail}`)}
          </span>
          <div className="text-[12.5px]">
            <CephVersionMark version={d.version} lag={d.lag} daemon="other" />
          </div>
        </li>
      ))}
    </ul>
  );
}
