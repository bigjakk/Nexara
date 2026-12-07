import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { Badge } from "@/components/ui/badge";
import { QueryStateNotice } from "@/components/QueryStateNotice";
import {
  useCluster,
  useClusterNodes,
} from "@/features/clusters/api/cluster-queries";
import { useSDNZones } from "../api/network-queries";
import { useSDNStatus } from "../api/sdn-status-queries";
import { offersOnNode, PVE_FEATURES } from "@/lib/pve-version";
import { SDNZoneNodeDialog } from "./SDNZoneNodeDialog";

const VARIANT = {
  available: "healthy",
  pending: "warning",
  error: "destructive",
} as const;

/**
 * The SDN Status view (pve-manager sdn/StatusView.js): every node by every
 * zone, with the zone's status on the node. A cell opens that zone on that
 * node. A node that could not be read says so in its row.
 */
export function SDNStatusView({ clusterId }: { clusterId: string }) {
  const { t } = useTranslation("networks");
  const status = useSDNStatus(clusterId);
  const { data: cluster } = useCluster(clusterId);
  const nodes = useClusterNodes(clusterId);
  const zones = useSDNZones(clusterId, "running");
  const [open, setOpen] = useState<{ zone: string; node: string } | null>(null);
  const rows = status.data?.nodes ?? [];
  const zoneNames = [
    ...new Set(rows.flatMap((n) => n.zones.map((z) => z.zone))),
  ].sort((a, b) => a.localeCompare(b));

  if (rows.length === 0) {
    return (
      <div className="px-[18px] pb-1">
        <QueryStateNotice
          query={status}
          subject={t("sdnStatus.subject")}
          empty={t("sdnStatus.noNodes")}
        />
      </div>
    );
  }
  // With no zone there is nothing to grid: say so, and keep the rows that
  // report a problem (an offline node, one that could not be read).
  const shown =
    zoneNames.length === 0 ? rows.filter((n) => n.offline || n.error) : rows;
  const typeOf = (zone: string) =>
    zones.data?.find((z) => z.zone === zone)?.type ?? "";
  const nodeVersion = (node: string) =>
    nodes.data?.find((n) => n.name === node)?.pve_version ?? "";
  return (
    <div className="overflow-x-auto">
      {zoneNames.length === 0 && (
        <p className="px-[18px] pb-2 text-sm text-muted-foreground">
          {t("sdnStatus.none")}
        </p>
      )}
      {shown.length > 0 && (
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>{t("sdnStatus.nodes")}</TableHead>
              {zoneNames.map((z) => (
                <TableHead key={z}>{z}</TableHead>
              ))}
            </TableRow>
          </TableHeader>
          <TableBody>
            {shown.map((n) => (
              <TableRow key={n.node}>
                <TableCell className="font-medium">{n.node}</TableCell>
                {n.offline || n.error ? (
                  <TableCell
                    colSpan={Math.max(zoneNames.length, 1)}
                    className={
                      n.offline ? "text-muted-foreground" : "text-destructive"
                    }
                  >
                    {n.offline
                      ? t("sdnStatus.offline")
                      : t("sdnStatus.unreadable")}
                  </TableCell>
                ) : (
                  zoneNames.map((z) => {
                    const s = n.zones.find((x) => x.zone === z)?.status;
                    return (
                      <TableCell key={z}>
                        {s === undefined ? (
                          "-"
                        ) : (
                          <Button
                            variant="ghost"
                            size="sm"
                            className="h-auto p-0"
                            aria-label={t("sdnStatus.zoneOnNode", {
                              zone: z,
                              node: n.node,
                            })}
                            onClick={() => {
                              setOpen({ zone: z, node: n.node });
                            }}
                          >
                            <Badge
                              variant={
                                s in VARIANT
                                  ? VARIANT[s as keyof typeof VARIANT]
                                  : "outline"
                              }
                            >
                              {s}
                            </Badge>
                          </Button>
                        )}
                      </TableCell>
                    );
                  })
                )}
              </TableRow>
            ))}
          </TableBody>
        </Table>
      )}
      {open && (
        <SDNZoneNodeDialog
          clusterId={clusterId}
          zone={open.zone}
          node={open.node}
          evpn={typeOf(open.zone) === "evpn"}
          evpnStatus={offersOnNode(
            cluster?.pve_version ?? "",
            nodeVersion(open.node),
            PVE_FEATURES.SDN_NODE_EVPN_STATUS,
          )}
          onClose={() => {
            setOpen(null);
          }}
        />
      )}
    </div>
  );
}
