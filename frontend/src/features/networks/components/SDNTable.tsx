import { useState, type ReactNode } from "react";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DialogDescription,
} from "@/components/ui/dialog";
import { Panel } from "@/components/page/Panel";
import { Segmented } from "@/components/ui/segmented";
import { Skeleton } from "@/components/ui/skeleton";
import { Tabs, TabsContent } from "@/components/ui/tabs";
import { Trash2, ChevronDown, ChevronRight, RefreshCw } from "lucide-react";
import { usePermissions } from "@/hooks/usePermissions";
import {
  useSDNZones,
  useSDNVNets,
  useDeleteSDNZone,
  useDeleteSDNVNet,
  useDeleteSDNSubnet,
  useSDNSubnets,
  useApplySDN,
  useSDNApplyImpact,
  useSDNControllers,
  useDeleteSDNController,
  useSDNIPAMs,
  useDeleteSDNIPAM,
  useSDNDNSPlugins,
  useDeleteSDNDNS,
} from "../api/network-queries";
import { ConfirmDeleteDialog } from "@/components/ConfirmDeleteDialog";
import { ObjectPermissionsButton } from "@/features/access/components/ObjectPermissions";
import { ClusterHistoryButton } from "@/features/history/components/ClusterHistoryButton";
import { clusterHistories } from "@/features/history/lib/cluster-histories";
import { CreateSDNZoneDialog } from "./CreateSDNZoneDialog";
import { CreateSDNVNetDialog } from "./CreateSDNVNetDialog";
import { CreateSDNSubnetDialog } from "./CreateSDNSubnetDialog";
import { CreateSDNControllerDialog } from "./CreateSDNControllerDialog";
import { CreateSDNIPAMDialog } from "./CreateSDNIPAMDialog";
import { CreateSDNDNSDialog } from "./CreateSDNDNSDialog";
import { SDNIPAMMappings } from "./SDNIPAMMappings";
import { SDNDryRunDialog } from "./SDNDryRunDialog";
import { SDNRevertDialog } from "./SDNRevertDialog";
import { PendingNetworkDiff } from "./PendingNetworkChanges";
import { useCluster } from "@/features/clusters/api/cluster-queries";
import {
  isPVEAtLeast,
  isPVEVersionKnown,
  PVE_FEATURES,
} from "@/lib/pve-version";
import { SDNVNetFirewall } from "./SDNVNetFirewall";
import { SDNStatusView } from "./SDNStatusView";
import { subnetCIDR } from "../lib/sdn-edit";
import {
  sdnPendingChanges,
  sdnStaged,
  type SDNPendingRow,
} from "../lib/sdn-pending";
import type { SDNSubnet, SDNVNet } from "../types/network";

interface SDNTableProps {
  clusterId: string;
}

/** What the role may do to SDN objects, as the routes check it. */
interface SDNAccess {
  /** Create, edit and apply: manage:network on the cluster. Without it each
   *  object's dialog opens read-only, the one place its settings show. */
  canEdit: boolean;
  /** Delete: delete:network on the cluster. */
  canRemove: boolean;
}

/** The trash button at the end of a row: quiet until it is pointed at. */
const ROW_DELETE_CLASS = "h-8 w-8 text-muted-foreground hover:text-destructive";

/** A row deleted but not applied: struck through, as Proxmox's grids draw it,
 *  all but its buttons. */
const DELETED_ROW = "[&>td:not(:last-child)]:line-through";

/** A VNet's pending keys as Proxmox spells them, by the row's own names. */
const VNET_RENAMES = { "isolate-ports": "isolate" };

/** A row's state in the pending view, as Proxmox's State column shows it, with
 *  what an apply would change in its tooltip (Utils.js render_sdn_pending_state). */
function SDNStateCell({ row }: { row: SDNPendingRow }) {
  const { t } = useTranslation("networks");
  if (row.state === undefined) return <TableCell />;
  const changes = row.state === "deleted" ? [] : sdnPendingChanges(row);
  return (
    <TableCell>
      <span
        className="text-amber-600 dark:text-amber-500"
        title={
          changes.length > 0
            ? t("sdnState.pendingChanges", { changes: changes.join(", ") })
            : undefined
        }
      >
        {t(`sdnState.${row.state}`, { defaultValue: row.state })}
      </span>
    </TableCell>
  );
}

/** A notice in place of a table, inside the flush panel's gutters. */
function Note({ children }: { children: ReactNode }) {
  return (
    <p className="px-[18px] pb-1 text-sm text-muted-foreground">{children}</p>
  );
}

interface DeleteConfirmButtonProps {
  name: string;
  kind: string;
  onConfirm: () => void;
  isPending: boolean;
  /** The row is deleted but not applied already. */
  disabled?: boolean;
}

function DeleteConfirmButton({
  name,
  kind,
  onConfirm,
  isPending,
  disabled = false,
}: DeleteConfirmButtonProps) {
  const [open, setOpen] = useState(false);

  return (
    <>
      <Button
        aria-label={`Delete ${kind} ${name}`}
        variant="ghost"
        size="icon"
        className={ROW_DELETE_CLASS}
        disabled={disabled}
        onClick={() => {
          setOpen(true);
        }}
      >
        <Trash2 className="h-4 w-4" />
      </Button>
      <Dialog open={open} onOpenChange={setOpen}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>Delete {kind}</DialogTitle>
            <DialogDescription>
              Are you sure you want to delete {kind} &quot;{name}&quot;? This
              action cannot be undone.
            </DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <Button
              variant="outline"
              onClick={() => {
                setOpen(false);
              }}
            >
              Cancel
            </Button>
            <Button
              variant="destructive"
              onClick={() => {
                onConfirm();
                setOpen(false);
              }}
              disabled={isPending}
            >
              Delete
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </>
  );
}

function VNetSubnetsRow({
  clusterId,
  vnetRow,
  canEdit,
  canRemove,
}: SDNAccess & {
  clusterId: string;
  /** The VNet as the pending view lists it. */
  vnetRow: SDNVNet;
}) {
  const { t } = useTranslation("networks");
  const raw = vnetRow;
  const vnet = sdnStaged(raw, VNET_RENAMES);
  const deleted = raw.state === "deleted";
  const [expanded, setExpanded] = useState(false);
  const { data: subnetRows, isLoading } = useSDNSubnets(
    clusterId,
    expanded ? vnet.vnet : "",
    "pending",
  );
  const subnets = subnetRows?.map((s) => ({ raw: s, row: sdnStaged(s) }));
  const deleteSubnet = useDeleteSDNSubnet(clusterId, vnet.vnet);
  const deleteVNet = useDeleteSDNVNet(clusterId);
  const [pendingSubnetDelete, setPendingSubnetDelete] =
    useState<SDNSubnet | null>(null);

  return (
    <>
      <TableRow
        className={`cursor-pointer ${deleted ? DELETED_ROW : ""}`}
        onClick={() => {
          setExpanded(!expanded);
        }}
      >
        <TableCell className="w-8 text-muted-foreground">
          {expanded ? (
            <ChevronDown className="h-4 w-4" />
          ) : (
            <ChevronRight className="h-4 w-4" />
          )}
        </TableCell>
        <TableCell className="font-medium">
          {vnet.vnet}
          <ClusterHistoryButton
            history={clusterHistories.sdnVnet(clusterId, vnet.vnet)}
            title={vnet.vnet}
          />
        </TableCell>
        <TableCell className="hidden md:table-cell">
          {vnet.alias || "-"}
        </TableCell>
        <TableCell>{vnet.zone}</TableCell>
        <TableCell>{vnet.tag ?? "-"}</TableCell>
        <TableCell className="hidden md:table-cell">
          {vnet.vlanaware ? t("common:yes") : t("common:no")}
        </TableCell>
        <SDNStateCell row={raw} />
        <TableCell
          className="py-1 text-right"
          onClick={(e) => {
            e.stopPropagation();
          }}
        >
          <div className="flex justify-end gap-1">
            <CreateSDNVNetDialog
              clusterId={clusterId}
              initialData={vnet}
              readOnly={!canEdit}
              disabled={deleted}
            />
            {canRemove && (
              <DeleteConfirmButton
                name={vnet.vnet}
                kind="VNet"
                onConfirm={() => {
                  deleteVNet.mutate(vnet.vnet);
                }}
                isPending={deleteVNet.isPending}
                disabled={deleted}
              />
            )}
          </div>
        </TableCell>
      </TableRow>
      {expanded && (
        <TableRow className="hover:bg-transparent">
          <TableCell
            colSpan={8}
            className="bg-foreground/[0.03] py-3 pl-[3.25rem]"
          >
            <div className="space-y-2">
              <div className="flex items-center justify-between gap-2">
                <span className="text-sm font-semibold">Subnets</span>
                {canEdit && (
                  <CreateSDNSubnetDialog
                    clusterId={clusterId}
                    vnet={vnet.vnet}
                  />
                )}
              </div>
              {isLoading ? (
                <p className="text-sm text-muted-foreground">Loading...</p>
              ) : !subnets || subnets.length === 0 ? (
                <p className="text-sm text-muted-foreground">
                  No subnets configured.
                </p>
              ) : (
                <div>
                  <Table>
                    <TableHeader>
                      <TableRow>
                        <TableHead className="pl-0">Subnet</TableHead>
                        <TableHead>Gateway</TableHead>
                        <TableHead>SNAT</TableHead>
                        <TableHead className="hidden md:table-cell">
                          {t("sdnSubnetDialog.columns.dnsPrefix")}
                        </TableHead>
                        <TableHead>{t("sdnState.column")}</TableHead>
                        <TableHead className="w-0 pr-0">
                          <span className="sr-only">Actions</span>
                        </TableHead>
                      </TableRow>
                    </TableHeader>
                    <TableBody>
                      {subnets.map(({ raw: rawSubnet, row: s }) => (
                        <TableRow
                          key={s.subnet}
                          className={
                            rawSubnet.state === "deleted"
                              ? DELETED_ROW
                              : undefined
                          }
                        >
                          <TableCell className="pl-0 font-mono text-[12.5px] font-medium">
                            {subnetCIDR(s)}
                            <ClusterHistoryButton
                              history={clusterHistories.sdnSubnet(
                                clusterId,
                                vnet.vnet,
                                s.subnet,
                              )}
                              title={s.subnet}
                            />
                          </TableCell>
                          <TableCell className="font-mono text-[12.5px]">
                            {s.gateway || "-"}
                          </TableCell>
                          <TableCell>{s.snat === 1 ? "Yes" : "No"}</TableCell>
                          <TableCell className="hidden md:table-cell">
                            {s.dnszoneprefix || "-"}
                          </TableCell>
                          <SDNStateCell row={rawSubnet} />
                          <TableCell className="py-1 pr-0 text-right">
                            <div className="flex justify-end gap-1">
                              <CreateSDNSubnetDialog
                                clusterId={clusterId}
                                vnet={vnet.vnet}
                                initialData={s}
                                readOnly={!canEdit}
                                disabled={rawSubnet.state === "deleted"}
                              />
                              {canRemove && (
                                <Button
                                  aria-label={`Delete Subnet ${s.subnet}`}
                                  variant="ghost"
                                  size="icon"
                                  className={ROW_DELETE_CLASS}
                                  onClick={() => {
                                    setPendingSubnetDelete(s);
                                  }}
                                  disabled={
                                    deleteSubnet.isPending ||
                                    rawSubnet.state === "deleted"
                                  }
                                >
                                  <Trash2 className="h-4 w-4" />
                                </Button>
                              )}
                            </div>
                          </TableCell>
                        </TableRow>
                      ))}
                    </TableBody>
                  </Table>
                </div>
              )}
            </div>
            {/* What Proxmox does, transcribed: the subnet DELETE (pve-network
                src/PVE/API2/Network/SDN/Subnets.pm) calls
                Subnets::del_subnet, which — only when the zone has an IPAM —
                removes it from that IPAM at once; the built-in PVE IPAM
                (Ipams/PVEPlugin.pm del_subnet) dies "cannot delete subnet
                ..., not empty" while any address other than the gateway is
                allocated. It then drops the subnet from sdn/subnets.cfg.
                Nodes build their SDN network from the running config, which
                only the SDN apply (PUT /cluster/sdn, "Apply sdn controller
                changes && reload") replaces — the Apply changes button. The
                SDN API's rollback (POST /cluster/sdn/rollback, the Revert
                button) rewrites subnets.cfg from the running config
                but does not touch the IPAM, so the dialog promises no undo. */}
            <ConfirmDeleteDialog
              target={pendingSubnetDelete}
              onClose={() => {
                setPendingSubnetDelete(null);
              }}
              onConfirm={(subnet) => {
                deleteSubnet.mutate(subnet.subnet);
              }}
              title={(subnet) => `Delete subnet ${subnet.subnet}?`}
              description={(subnet) => (
                <>
                  <span className="block">
                    Proxmox removes subnet {subnet.subnet} from VNet {vnet.vnet}{" "}
                    in the SDN configuration now. If the zone uses an IPAM, the
                    subnet is removed from it immediately too; the built-in PVE
                    IPAM refuses while addresses other than the gateway are
                    still allocated in the subnet.
                  </span>
                  <span className="mt-2 block">
                    The nodes keep using the subnet until SDN changes are
                    applied (Apply changes). Nexara cannot undo the delete: to
                    get the subnet back, create it again.
                  </span>
                </>
              )}
              confirmLabel="Delete subnet"
            />
          </TableCell>
        </TableRow>
      )}
    </>
  );
}

function ControllersTab({
  clusterId,
  canEdit,
  canRemove,
}: SDNAccess & { clusterId: string }) {
  const { t } = useTranslation("networks");
  const { data: controllerRows, isLoading } = useSDNControllers(
    clusterId,
    "pending",
  );
  const controllers = controllerRows?.map((c) => ({
    raw: c,
    row: sdnStaged(c),
  }));
  const deleteController = useDeleteSDNController(clusterId);

  if (isLoading) {
    return <Note>Loading...</Note>;
  }

  return (
    <>
      {!controllers || controllers.length === 0 ? (
        <Note>No SDN controllers configured.</Note>
      ) : (
        <div>
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Controller</TableHead>
                <TableHead>Type</TableHead>
                <TableHead>{t("sdnControllerDialog.columns.node")}</TableHead>
                <TableHead>ASN</TableHead>
                <TableHead>Peers</TableHead>
                <TableHead>{t("sdnState.column")}</TableHead>
                <TableHead className="w-0">
                  <span className="sr-only">Actions</span>
                </TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {controllers.map(({ raw: rawCtrl, row: ctrl }) => (
                <TableRow
                  key={ctrl.controller}
                  className={
                    rawCtrl.state === "deleted" ? DELETED_ROW : undefined
                  }
                >
                  <TableCell className="font-medium">
                    {ctrl.controller}
                    <ClusterHistoryButton
                      history={clusterHistories.sdnController(
                        clusterId,
                        ctrl.controller,
                      )}
                      title={ctrl.controller}
                    />
                  </TableCell>
                  <TableCell>{ctrl.type}</TableCell>
                  <TableCell>{ctrl.node || ctrl.nodes || "-"}</TableCell>
                  <TableCell>{ctrl.asn ?? "-"}</TableCell>
                  <TableCell>{ctrl.peers || "-"}</TableCell>
                  <SDNStateCell row={rawCtrl} />
                  <TableCell className="py-1 text-right">
                    <div className="flex justify-end gap-1">
                      <CreateSDNControllerDialog
                        clusterId={clusterId}
                        initialData={ctrl}
                        readOnly={!canEdit}
                        disabled={rawCtrl.state === "deleted"}
                      />
                      {canRemove && (
                        <DeleteConfirmButton
                          name={ctrl.controller}
                          kind="Controller"
                          onConfirm={() => {
                            deleteController.mutate(ctrl.controller);
                          }}
                          isPending={deleteController.isPending}
                          disabled={rawCtrl.state === "deleted"}
                        />
                      )}
                    </div>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </div>
      )}
    </>
  );
}

function IPAMTab({
  clusterId,
  canEdit,
  canRemove,
}: SDNAccess & { clusterId: string }) {
  const { data: ipams, isLoading } = useSDNIPAMs(clusterId);
  const deleteIPAM = useDeleteSDNIPAM(clusterId);

  if (isLoading) {
    return <Note>Loading...</Note>;
  }

  return (
    <>
      {!ipams || ipams.length === 0 ? (
        <Note>No IPAM plugins configured.</Note>
      ) : (
        <div>
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>IPAM</TableHead>
                <TableHead>Type</TableHead>
                <TableHead>URL</TableHead>
                <TableHead className="w-0">
                  <span className="sr-only">Actions</span>
                </TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {ipams.map((ipam) => (
                <TableRow key={ipam.ipam}>
                  <TableCell className="font-medium">
                    {ipam.ipam}
                    <ClusterHistoryButton
                      history={clusterHistories.sdnIpam(clusterId, ipam.ipam)}
                      title={ipam.ipam}
                    />
                  </TableCell>
                  <TableCell>{ipam.type}</TableCell>
                  <TableCell>{ipam.url || "-"}</TableCell>
                  <TableCell className="py-1 text-right">
                    <div className="flex justify-end gap-1">
                      <CreateSDNIPAMDialog
                        clusterId={clusterId}
                        initialData={ipam}
                        readOnly={!canEdit}
                      />
                      {canRemove && (
                        <DeleteConfirmButton
                          name={ipam.ipam}
                          kind="IPAM"
                          onConfirm={() => {
                            deleteIPAM.mutate(ipam.ipam);
                          }}
                          isPending={deleteIPAM.isPending}
                        />
                      )}
                    </div>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </div>
      )}
    </>
  );
}

function DNSTab({
  clusterId,
  canEdit,
  canRemove,
}: SDNAccess & { clusterId: string }) {
  const { data: dnsPlugins, isLoading } = useSDNDNSPlugins(clusterId);
  const deleteDNS = useDeleteSDNDNS(clusterId);

  if (isLoading) {
    return <Note>Loading...</Note>;
  }

  return (
    <>
      {!dnsPlugins || dnsPlugins.length === 0 ? (
        <Note>No DNS plugins configured.</Note>
      ) : (
        <div>
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>DNS</TableHead>
                <TableHead>Type</TableHead>
                <TableHead>URL</TableHead>
                <TableHead className="w-0">
                  <span className="sr-only">Actions</span>
                </TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {dnsPlugins.map((dns) => (
                <TableRow key={dns.dns}>
                  <TableCell className="font-medium">
                    {dns.dns}
                    <ClusterHistoryButton
                      history={clusterHistories.sdnDns(clusterId, dns.dns)}
                      title={dns.dns}
                    />
                  </TableCell>
                  <TableCell>{dns.type}</TableCell>
                  <TableCell>{dns.url || "-"}</TableCell>
                  <TableCell className="py-1 text-right">
                    <div className="flex justify-end gap-1">
                      <CreateSDNDNSDialog
                        clusterId={clusterId}
                        initialData={dns}
                        readOnly={!canEdit}
                      />
                      {canRemove && (
                        <DeleteConfirmButton
                          name={dns.dns}
                          kind="DNS"
                          onConfirm={() => {
                            deleteDNS.mutate(dns.dns);
                          }}
                          isPending={deleteDNS.isPending}
                        />
                      )}
                    </div>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </div>
      )}
    </>
  );
}

/** The kinds of SDN object, in the order the switch shows them. */
const SDN_VIEWS = [
  { value: "zones", label: "Zones" },
  { value: "vnets", label: "VNets" },
  { value: "controllers", label: "Controllers" },
  { value: "ipam", label: "IPAM" },
  { value: "dhcp", label: "DHCP mappings" },
  { value: "dns", label: "DNS" },
  { value: "status", label: "Status" },
  { value: "vnetfw", label: "VNet firewall" },
] as const;

function countOf(count: number, one: string, many: string): string {
  return `${String(count)} ${count === 1 ? one : many}`;
}

export function SDNTable({ clusterId }: SDNTableProps) {
  // The grids read the pending view, as Proxmox's do: a change not yet applied
  // shows with its state, and a deleted object stays listed until the apply.
  const { data: zoneRows, isLoading: zonesLoading } = useSDNZones(
    clusterId,
    "pending",
  );
  const { data: vnets, isLoading: vnetsLoading } = useSDNVNets(
    clusterId,
    "pending",
  );
  const zones = zoneRows?.map((z) => ({ raw: z, row: sdnStaged(z) }));
  const deleteZone = useDeleteSDNZone(clusterId);
  const applySDN = useApplySDN(clusterId);
  const [applyOpen, setApplyOpen] = useState(false);
  // The answer (by its timestamp) the box was ticked for; any newer answer
  // leaves it unticked.
  const [ackedAt, setAckedAt] = useState<number | null>(null);
  const { t } = useTranslation("networks");
  const impact = useSDNApplyImpact(clusterId, applyOpen);
  // A node that is pending, one that could not be read, and an impact check
  // that failed or is still running all hold Apply until acknowledged: an
  // unknown is not "no changes".
  const impactNodes = (impact.data?.nodes ?? []).filter(
    (n) => n.pending || n.error,
  );
  // isFetching, not just isPending: on a reopen the observer still holds the
  // previous answer while the new read is in flight.
  const checking = impact.isPending || impact.isFetching;
  const answerStamp = Math.max(impact.dataUpdatedAt, impact.errorUpdatedAt);
  const applyNodeChanges = !checking && ackedAt === answerStamp;
  const needsAck = checking || impact.isError || impactNodes.length > 0;
  const { canManage, canDelete, canView } = usePermissions();
  const access: SDNAccess = {
    canEdit: canManage("network"),
    canRemove: canDelete("network"),
  };
  const { canEdit, canRemove } = access;

  // The panels are Radix tab panels, so only the kind on show is mounted and
  // reads its data; the switch in the panel picks it.
  const [view, setView] = useState("zones");
  // A VNet's firewall is Proxmox 8.3's; offered while the release is unknown.
  const pveVersion = useCluster(clusterId).data?.pve_version ?? "";
  const vnetFirewall =
    !isPVEVersionKnown(pveVersion) ||
    isPVEAtLeast(pveVersion, PVE_FEATURES.SDN_VNET_FIREWALL);

  if (zonesLoading || vnetsLoading) {
    return (
      <Panel title="SDN" aside="Loading...">
        <Skeleton className="h-24 w-full" />
      </Panel>
    );
  }

  return (
    <>
      <Tabs value={view} onValueChange={setView}>
        <Panel
          flush
          title="SDN"
          aside={`${countOf(zones?.length ?? 0, "zone", "zones")}, ${countOf(vnets?.length ?? 0, "VNet", "VNets")}. A change reaches the nodes when it is applied.`}
          actions={
            canEdit || canView("network") ? (
              <>
                {canView("network") && (
                  <SDNDryRunDialog clusterId={clusterId} />
                )}
                {canEdit && (
                  <Button
                    variant="outline"
                    size="sm"
                    onClick={() => {
                      setAckedAt(null);
                      setApplyOpen(true);
                    }}
                    disabled={applySDN.isPending}
                  >
                    <RefreshCw className="h-4 w-4" />
                    Apply changes
                  </Button>
                )}
                {canEdit && canRemove && (
                  <SDNRevertDialog clusterId={clusterId} />
                )}
                {canEdit && view === "zones" && (
                  <CreateSDNZoneDialog clusterId={clusterId} />
                )}
                {canEdit && view === "vnets" && (
                  <CreateSDNVNetDialog clusterId={clusterId} />
                )}
                {canEdit && view === "controllers" && (
                  <CreateSDNControllerDialog clusterId={clusterId} />
                )}
                {canEdit && view === "ipam" && (
                  <CreateSDNIPAMDialog clusterId={clusterId} />
                )}
                {canEdit && view === "dns" && (
                  <CreateSDNDNSDialog clusterId={clusterId} />
                )}
              </>
            ) : undefined
          }
        >
          <div className="px-[18px] pb-3">
            <Segmented
              aria-label="SDN objects"
              value={view}
              onValueChange={setView}
              options={SDN_VIEWS.filter(
                (v) => v.value !== "vnetfw" || vnetFirewall,
              )}
            />
          </div>

          {/* Each panel is named by its kind: a dialog whose opener is gone
              when it closes (a deleted row) sends focus to the panel. */}
          <TabsContent
            value="zones"
            aria-label="Zones"
            aria-labelledby={undefined}
            className="mt-0"
          >
            {!zones || zones.length === 0 ? (
              <Note>
                No SDN zones configured. SDN may not be enabled on this cluster.
              </Note>
            ) : (
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>Zone</TableHead>
                    <TableHead>Type</TableHead>
                    <TableHead>MTU</TableHead>
                    <TableHead className="hidden md:table-cell">
                      {t("sdnZoneDialog.columns.ipam")}
                    </TableHead>
                    <TableHead className="hidden md:table-cell">
                      {t("sdnZoneDialog.columns.domain")}
                    </TableHead>
                    <TableHead className="hidden md:table-cell">
                      {t("sdnZoneDialog.columns.dns")}
                    </TableHead>
                    <TableHead className="hidden md:table-cell">
                      {t("sdnZoneDialog.columns.reverseDns")}
                    </TableHead>
                    <TableHead>Nodes</TableHead>
                    <TableHead>{t("sdnState.column")}</TableHead>
                    <TableHead className="w-0">
                      <span className="sr-only">Actions</span>
                    </TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {zones.map(({ raw: rawZone, row: zone }) => (
                    <TableRow
                      key={zone.zone}
                      className={
                        rawZone.state === "deleted" ? DELETED_ROW : undefined
                      }
                    >
                      <TableCell className="font-medium">
                        {zone.zone}
                        <ClusterHistoryButton
                          history={clusterHistories.sdnZone(
                            clusterId,
                            zone.zone,
                          )}
                          title={zone.zone}
                        />
                      </TableCell>
                      <TableCell>{zone.type}</TableCell>
                      <TableCell>{zone.mtu || "-"}</TableCell>
                      <TableCell className="hidden md:table-cell">
                        {zone.ipam || "-"}
                      </TableCell>
                      <TableCell className="hidden md:table-cell">
                        {zone.dnszone || "-"}
                      </TableCell>
                      <TableCell className="hidden md:table-cell">
                        {zone.dns || "-"}
                      </TableCell>
                      <TableCell className="hidden md:table-cell">
                        {zone.reversedns || "-"}
                      </TableCell>
                      <TableCell>{zone.nodes || "All"}</TableCell>
                      <SDNStateCell row={rawZone} />
                      <TableCell className="py-1 text-right">
                        <div className="flex justify-end gap-1">
                          <ObjectPermissionsButton
                            clusterId={clusterId}
                            path={`/sdn/zones/${zone.zone}`}
                          />
                          <CreateSDNZoneDialog
                            clusterId={clusterId}
                            initialData={zone}
                            readOnly={!canEdit}
                            disabled={rawZone.state === "deleted"}
                          />
                          {canRemove && (
                            <DeleteConfirmButton
                              name={zone.zone}
                              kind="Zone"
                              onConfirm={() => {
                                deleteZone.mutate(zone.zone);
                              }}
                              isPending={deleteZone.isPending}
                              disabled={rawZone.state === "deleted"}
                            />
                          )}
                        </div>
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            )}
          </TabsContent>

          <TabsContent
            value="vnets"
            aria-label="VNets"
            aria-labelledby={undefined}
            className="mt-0"
          >
            {!vnets || vnets.length === 0 ? (
              <Note>No VNets configured.</Note>
            ) : (
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead className="w-8" />
                    <TableHead>VNet</TableHead>
                    <TableHead className="hidden md:table-cell">
                      {t("sdnVNetDialog.columns.alias")}
                    </TableHead>
                    <TableHead>Zone</TableHead>
                    <TableHead>{t("sdnVNetDialog.columns.tag")}</TableHead>
                    <TableHead className="hidden md:table-cell">
                      {t("sdnVNetDialog.columns.vlanaware")}
                    </TableHead>
                    <TableHead>{t("sdnState.column")}</TableHead>
                    <TableHead className="w-0">
                      <span className="sr-only">Actions</span>
                    </TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {vnets.map((vnet) => (
                    <VNetSubnetsRow
                      key={vnet.vnet}
                      clusterId={clusterId}
                      vnetRow={vnet}
                      {...access}
                    />
                  ))}
                </TableBody>
              </Table>
            )}
          </TabsContent>

          <TabsContent
            value="controllers"
            aria-label="Controllers"
            aria-labelledby={undefined}
            className="mt-0"
          >
            <ControllersTab clusterId={clusterId} {...access} />
          </TabsContent>

          <TabsContent
            value="ipam"
            aria-label="IPAM"
            aria-labelledby={undefined}
            className="mt-0"
          >
            <IPAMTab clusterId={clusterId} {...access} />
          </TabsContent>

          <TabsContent
            value="dhcp"
            aria-label="DHCP mappings"
            aria-labelledby={undefined}
            className="mt-0"
          >
            <SDNIPAMMappings clusterId={clusterId} {...access} />
          </TabsContent>

          <TabsContent
            value="dns"
            aria-label="DNS"
            aria-labelledby={undefined}
            className="mt-0"
          >
            <DNSTab clusterId={clusterId} {...access} />
          </TabsContent>

          <TabsContent
            value="status"
            aria-label="Status"
            aria-labelledby={undefined}
            className="mt-0"
          >
            <SDNStatusView clusterId={clusterId} />
          </TabsContent>

          <TabsContent
            value="vnetfw"
            aria-label="VNet firewall"
            aria-labelledby={undefined}
            className="mt-0"
          >
            <SDNVNetFirewall clusterId={clusterId} />
          </TabsContent>
        </Panel>
      </Tabs>

      <Dialog open={applyOpen} onOpenChange={setApplyOpen}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>Apply SDN changes</DialogTitle>
            <DialogDescription>
              This will apply all pending SDN configuration changes to the
              cluster. Are you sure?
            </DialogDescription>
          </DialogHeader>
          <p className="text-sm text-muted-foreground">
            {t("sdnApplyNodeWarning")}
          </p>
          {impact.isError && !checking && (
            <p role="alert" className="text-sm text-destructive">
              {t("sdnApplyImpactUnreadable")}
            </p>
          )}
          {impactNodes.length > 0 && (
            <div className="max-h-60 space-y-2 overflow-y-auto">
              {impactNodes.map((n) => (
                <div key={n.node} className="text-sm">
                  <div className="font-medium">{n.node}</div>
                  {n.error ? (
                    <p className="text-destructive">
                      {t("sdnApplyNodeUnreadable")}
                    </p>
                  ) : (
                    <PendingNetworkDiff diff={n.diff ?? ""} />
                  )}
                </div>
              ))}
            </div>
          )}
          {checking && (
            <p className="text-sm text-muted-foreground">
              {t("sdnApplyChecking")}
            </p>
          )}
          {needsAck && !checking && (
            <label className="flex items-center gap-2 text-sm">
              <Checkbox
                checked={applyNodeChanges}
                onCheckedChange={(v) => {
                  setAckedAt(v === true ? answerStamp : null);
                }}
              />
              {impactNodes.length > 0
                ? t("sdnApplyAcknowledge")
                : t("sdnApplyAcknowledgeUnchecked")}
            </label>
          )}
          <DialogFooter>
            <Button
              variant="outline"
              onClick={() => {
                setApplyOpen(false);
              }}
            >
              Cancel
            </Button>
            <Button
              onClick={() => {
                applySDN.mutate(undefined, {
                  onSuccess: () => {
                    setApplyOpen(false);
                  },
                });
              }}
              disabled={
                applySDN.isPending ||
                checking ||
                (needsAck && !applyNodeChanges)
              }
            >
              Apply
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </>
  );
}
