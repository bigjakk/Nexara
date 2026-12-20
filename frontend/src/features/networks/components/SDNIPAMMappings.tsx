import { Fragment, useMemo, useState } from "react";
import { Link } from "react-router-dom";
import { Trash2 } from "lucide-react";
import { useTranslation } from "react-i18next";
import { ConfirmDeleteDialog } from "@/components/ConfirmDeleteDialog";
import { Button } from "@/components/ui/button";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { useClusterVMs } from "@/features/clusters/api/cluster-queries";
import { guestLinksByVmid } from "@/features/vms/lib/guest-links";
import {
  useDeleteSDNIPMapping,
  useSDNIPAMs,
  useSDNIPMappings,
} from "../api/network-queries";
import type { SDNIPMapping } from "../types/network";
import { SDNIPMappingDialog } from "./SDNIPMappingDialog";

interface SDNIPAMMappingsProps {
  clusterId: string;
  canEdit: boolean;
  canRemove: boolean;
}

/** Proxmox's IPAM tree flattened: a header row per VNet (zone / VNet, with
 *  Add), then its mappings by subnet. The gateway is shown, never edited. */
export function SDNIPAMMappings({
  clusterId,
  canEdit,
  canRemove,
}: SDNIPAMMappingsProps) {
  const { t } = useTranslation("networks");
  const { data: ipams, isLoading: ipamsLoading } = useSDNIPAMs(clusterId);
  const hasPve = ipams?.some((i) => i.ipam === "pve") ?? false;
  const { data: rows, isLoading } = useSDNIPMappings(clusterId, hasPve);
  const { data: vms } = useClusterVMs(clusterId);
  const guests = useMemo(
    () => guestLinksByVmid(vms, clusterId),
    [vms, clusterId],
  );
  const remove = useDeleteSDNIPMapping(clusterId);
  const [pending, setPending] = useState<SDNIPMapping | null>(null);

  const groups = useMemo(() => {
    const byVnet = new Map<string, SDNIPMapping[]>();
    for (const r of rows ?? []) {
      const key = `${r.zone}\u0000${r.vnet}`;
      byVnet.set(key, [...(byVnet.get(key) ?? []), r]);
    }
    return [...byVnet.entries()]
      .sort(([a], [b]) => a.localeCompare(b))
      .map(([key, list]) => ({
        key,
        zone: list[0]?.zone ?? "",
        vnet: list[0]?.vnet ?? "",
        list: [...list].sort(
          (a, b) =>
            a.subnet.localeCompare(b.subnet) ||
            a.ip.localeCompare(b.ip, undefined, { numeric: true }),
        ),
      }));
  }, [rows]);

  const note = (text: string) => (
    <p className="px-[18px] pb-1 text-sm text-muted-foreground">{text}</p>
  );
  if (ipamsLoading || (hasPve && isLoading)) return note(t("sdnIpam.loading"));
  if (!hasPve) return note(t("sdnIpam.none"));
  if (groups.length === 0) return note(t("sdnIpam.empty"));

  return (
    <div>
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>{t("sdnIpam.columns.name")}</TableHead>
            <TableHead>{t("sdnIpam.columns.subnet")}</TableHead>
            <TableHead>{t("sdnIpam.columns.ip")}</TableHead>
            <TableHead>{t("sdnIpam.columns.mac")}</TableHead>
            <TableHead>{t("sdnIpam.columns.gateway")}</TableHead>
            <TableHead className="w-24" />
          </TableRow>
        </TableHeader>
        <TableBody>
          {groups.map((g) => (
            <Fragment key={g.key}>
              <TableRow className="bg-muted/40">
                <TableCell colSpan={5} className="font-medium">
                  {g.zone} / {g.vnet}
                </TableCell>
                <TableCell className="text-right">
                  {canEdit && (
                    <SDNIPMappingDialog
                      clusterId={clusterId}
                      vnet={g.vnet}
                      zone={g.zone}
                    />
                  )}
                </TableCell>
              </TableRow>
              {g.list.map((m) => {
                const guest = m.vmid !== undefined ? guests.get(m.vmid) : null;
                return (
                  <TableRow key={`${m.subnet}|${m.ip}`}>
                    <TableCell>
                      {m.vmid !== undefined ? (
                        <>
                          {guest ? (
                            <Link className="underline" to={guest.path}>
                              {guest.name}
                            </Link>
                          ) : (
                            (m.hostname ?? "")
                          )}{" "}
                          <span className="text-muted-foreground">
                            ({m.vmid})
                          </span>
                        </>
                      ) : (
                        (m.hostname ?? "-")
                      )}
                    </TableCell>
                    <TableCell>{m.subnet}</TableCell>
                    <TableCell>{m.ip}</TableCell>
                    <TableCell>{m.mac ?? "-"}</TableCell>
                    <TableCell>
                      {m.gateway ? t("sdnIpam.gateway") : ""}
                    </TableCell>
                    <TableCell className="text-right">
                      {!m.gateway && m.mac && (
                        <div className="flex justify-end gap-1">
                          {canEdit && (
                            <SDNIPMappingDialog
                              clusterId={clusterId}
                              vnet={m.vnet}
                              zone={m.zone}
                              mapping={m}
                            />
                          )}
                          {canRemove && (
                            <Button
                              aria-label={`Delete mapping ${m.mac}`}
                              variant="ghost"
                              size="icon"
                              className="h-8 w-8 text-muted-foreground hover:text-destructive"
                              onClick={() => {
                                setPending(m);
                              }}
                            >
                              <Trash2 className="h-4 w-4" />
                            </Button>
                          )}
                        </div>
                      )}
                    </TableCell>
                  </TableRow>
                );
              })}
            </Fragment>
          ))}
        </TableBody>
      </Table>
      <ConfirmDeleteDialog
        target={pending}
        onClose={() => {
          setPending(null);
        }}
        onConfirm={(m) => {
          remove.mutate({
            vnet: m.vnet,
            zone: m.zone,
            ip: m.ip,
            mac: m.mac ?? "",
          });
        }}
        title={(m) => t("sdnIpam.deleteTitle", { mac: m.mac ?? "", ip: m.ip })}
        description={(m) => t("sdnIpam.deleteBody", { vnet: m.vnet })}
        confirmLabel={t("sdnIpam.deleteConfirm")}
      />
    </div>
  );
}
