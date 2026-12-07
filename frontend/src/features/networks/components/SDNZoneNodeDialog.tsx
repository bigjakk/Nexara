import { useMemo, useState } from "react";
import { Link } from "react-router-dom";
import { useTranslation } from "react-i18next";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Segmented } from "@/components/ui/segmented";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { QueryStateNotice } from "@/components/QueryStateNotice";
import { useClusterVMs } from "@/features/clusters/api/cluster-queries";
import { guestLinksByVmid } from "@/features/vms/lib/guest-links";
import {
  useSDNMACVRF,
  useSDNZoneNode,
  type SDNBridge,
  type SDNIPVRFRoute,
  type SDNZoneContentVNet,
} from "../api/sdn-status-queries";

type View = "content" | "bridges" | "ipVrf" | "macVrf";

interface SDNZoneNodeDialogProps {
  clusterId: string;
  zone: string;
  node: string;
  /** The zone is an EVPN zone: it has an IP-VRF and its VNets a MAC-VRF. */
  evpn: boolean;
  /** The node answers bridges, ip-vrf and mac-vrf (Proxmox VE 9.1). */
  evpnStatus: boolean;
  onClose: () => void;
}

/**
 * One zone on one node, as Proxmox's network browser shows it
 * (pve-manager sdn/NetworkBrowser.js): the zone's VNets with their status,
 * its bridges with the guests on their ports and, for an EVPN zone on a node
 * that has them, the IP-VRF and each VNet's MAC-VRF.
 */
export function SDNZoneNodeDialog({
  clusterId,
  zone,
  node,
  evpn,
  evpnStatus,
  onClose,
}: SDNZoneNodeDialogProps) {
  const { t } = useTranslation("networks");
  const [view, setView] = useState<View>("content");
  const views: View[] = [
    "content",
    ...(evpnStatus ? (["bridges"] as const) : []),
    ...(evpnStatus && evpn ? (["ipVrf", "macVrf"] as const) : []),
  ];
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DialogContent className="max-w-3xl">
        <DialogHeader>
          <DialogTitle>{t("sdnStatus.zoneOnNode", { zone, node })}</DialogTitle>
          <DialogDescription>{t("sdnStatus.description")}</DialogDescription>
        </DialogHeader>
        {views.length > 1 && (
          <Segmented
            aria-label={t("sdnStatus.view")}
            value={view}
            onValueChange={setView}
            options={views.map((v) => ({
              value: v,
              label: t(`sdnStatus.views.${v}`),
            }))}
          />
        )}
        {view === "content" && (
          <Content clusterId={clusterId} zone={zone} node={node} />
        )}
        {view === "bridges" && (
          <Bridges clusterId={clusterId} zone={zone} node={node} />
        )}
        {view === "ipVrf" && (
          <IPVRF clusterId={clusterId} zone={zone} node={node} />
        )}
        {view === "macVrf" && (
          <MACVRF clusterId={clusterId} zone={zone} node={node} />
        )}
      </DialogContent>
    </Dialog>
  );
}

interface PaneProps {
  clusterId: string;
  zone: string;
  node: string;
}

function Content({ clusterId, zone, node }: PaneProps) {
  const { t } = useTranslation("networks");
  const q = useSDNZoneNode<SDNZoneContentVNet>(
    clusterId,
    zone,
    node,
    "content",
  );
  if (!q.data || q.data.length === 0) {
    return (
      <QueryStateNotice
        query={q}
        subject={t("sdnStatus.subject")}
        empty={t("sdnStatus.noContent")}
      />
    );
  }
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>{t("sdnStatus.vnetColumn")}</TableHead>
          <TableHead>{t("sdnStatus.status")}</TableHead>
          <TableHead>{t("sdnStatus.message")}</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {q.data.map((v) => (
          <TableRow key={v.vnet}>
            <TableCell className="font-medium">{v.vnet}</TableCell>
            <TableCell>{v.status ?? "-"}</TableCell>
            <TableCell>{v.statusmsg ?? "-"}</TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  );
}

function Bridges({ clusterId, zone, node }: PaneProps) {
  const { t } = useTranslation("networks");
  const q = useSDNZoneNode<SDNBridge>(clusterId, zone, node, "bridges");
  const { data: vms } = useClusterVMs(clusterId);
  const guests = useMemo(
    () => guestLinksByVmid(vms, clusterId),
    [vms, clusterId],
  );
  if (!q.data || q.data.length === 0) {
    return (
      <QueryStateNotice
        query={q}
        subject={t("sdnStatus.subject")}
        empty={t("sdnStatus.noBridges")}
      />
    );
  }
  return (
    <div className="max-h-96 space-y-4 overflow-auto">
      {q.data.map((b) => (
        <div key={b.name}>
          <div className="text-sm font-medium">
            {b.name}
            {String(b.vlan_filtering) === "1" && (
              <span className="ml-2 text-muted-foreground">
                {t("sdnStatus.vlanAware")}
              </span>
            )}
          </div>
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t("sdnStatus.port")}</TableHead>
                <TableHead>{t("sdnStatus.guest")}</TableHead>
                <TableHead>{t("sdnStatus.nic")}</TableHead>
                <TableHead>{t("sdnStatus.primaryVlan")}</TableHead>
                <TableHead>{t("sdnStatus.vlans")}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {b.ports.map((p) => {
                const guest =
                  p.vmid !== undefined ? guests.get(p.vmid) : undefined;
                return (
                  <TableRow key={p.name}>
                    <TableCell>{p.name}</TableCell>
                    <TableCell>
                      {p.vmid === undefined ? (
                        "-"
                      ) : guest ? (
                        <Link className="underline" to={guest.path}>
                          {guest.name} ({p.vmid})
                        </Link>
                      ) : (
                        p.vmid
                      )}
                    </TableCell>
                    <TableCell>{p.index ?? "-"}</TableCell>
                    <TableCell>{p.primary_vlan ?? "-"}</TableCell>
                    <TableCell>{p.vlans?.join(", ") || "-"}</TableCell>
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
        </div>
      ))}
    </div>
  );
}

function IPVRF({ clusterId, zone, node }: PaneProps) {
  const { t } = useTranslation("networks");
  const q = useSDNZoneNode<SDNIPVRFRoute>(clusterId, zone, node, "ip-vrf");
  if (!q.data || q.data.length === 0) {
    return (
      <QueryStateNotice
        query={q}
        subject={t("sdnStatus.subject")}
        empty={t("sdnStatus.noRoutes")}
      />
    );
  }
  return (
    <div className="max-h-96 overflow-auto">
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>{t("sdnStatus.ip")}</TableHead>
            <TableHead>{t("sdnStatus.metric")}</TableHead>
            <TableHead>{t("sdnStatus.protocol")}</TableHead>
            <TableHead>{t("sdnStatus.nexthops")}</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {q.data.map((r) => (
            <TableRow key={`${r.ip}|${r.protocol}|${r.nexthops.join(",")}`}>
              <TableCell>{r.ip}</TableCell>
              <TableCell>{r.metric}</TableCell>
              <TableCell>{r.protocol}</TableCell>
              <TableCell>{r.nexthops.join(", ")}</TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
    </div>
  );
}

function MACVRF({ clusterId, zone, node }: PaneProps) {
  const { t } = useTranslation("networks");
  const content = useSDNZoneNode<SDNZoneContentVNet>(
    clusterId,
    zone,
    node,
    "content",
  );
  const vnets = (content.data ?? []).map((v) => v.vnet);
  const [picked, setPicked] = useState("");
  const vnet = vnets.includes(picked) ? picked : (vnets[0] ?? "");
  const q = useSDNMACVRF(clusterId, vnet, node);
  if (vnets.length === 0) {
    return (
      <QueryStateNotice
        query={content}
        subject={t("sdnStatus.subject")}
        empty={t("sdnStatus.noContent")}
      />
    );
  }
  return (
    <div className="space-y-3">
      <Select value={vnet} onValueChange={setPicked}>
        <SelectTrigger aria-label={t("sdnStatus.vnet")} className="sm:w-56">
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          {vnets.map((v) => (
            <SelectItem key={v} value={v}>
              {v}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
      {!q.data || q.data.length === 0 ? (
        <QueryStateNotice
          query={q}
          subject={t("sdnStatus.subject")}
          empty={t("sdnStatus.noRoutes")}
          identity={vnet}
        />
      ) : (
        <div className="max-h-96 overflow-auto">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t("sdnStatus.ip")}</TableHead>
                <TableHead>{t("sdnStatus.mac")}</TableHead>
                <TableHead>{t("sdnStatus.nexthop")}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {q.data.map((r) => (
                <TableRow key={`${r.ip}|${r.mac}`}>
                  <TableCell>{r.ip}</TableCell>
                  <TableCell>{r.mac}</TableCell>
                  <TableCell>{r.nexthop}</TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </div>
      )}
    </div>
  );
}
