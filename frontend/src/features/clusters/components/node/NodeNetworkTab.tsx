import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Eye, Pencil, Trash2 } from "lucide-react";

import { Panel } from "@/components/page/Panel";
import { QueryStateNotice } from "@/components/QueryStateNotice";
import { Button } from "@/components/ui/button";
import { usePermissions } from "@/hooks/usePermissions";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import {
  useNodeNetworkInterfaces as useNodeNetworkInterfacesLive,
  useDeleteNetworkInterface,
} from "@/features/networks/api/network-queries";
import type { NetworkInterface } from "@/features/networks/types/network";
import { CreateInterfaceDialog } from "@/features/networks/components/CreateInterfaceDialog";
import { NetworkApplyRevertButtons } from "@/features/networks/components/NetworkApplyRevertButtons";
import { PendingNetworkChanges } from "@/features/networks/components/PendingNetworkChanges";
import { InterfaceFormDialog } from "@/features/networks/components/InterfaceFormDialog";
import { ConfirmInterfaceDeleteDialog } from "@/features/networks/components/ConfirmInterfaceDeleteDialog";
import {
  forwardChoiceOf,
  interfaceAddresses,
  interfaceGateways,
  interfacePorts,
  interfaceTypeLabel,
  nodeOffersVRF,
} from "@/features/networks/components/interface-fields";
import { useClusterNodes } from "../../api/cluster-queries";
import { NodeHostsPanel } from "./NodeHostsPanel";
import { NoValue, StateText } from "./StateText";

/** Proxmox's grid: Enabled, Disabled, or Default while it is not set. */
const FORWARD_LABEL_KEYS = {
  default: "interfaceForm.forwardDefault",
  "1": "interfaceForm.forwardEnabled",
  "0": "interfaceForm.forwardDisabled",
} as const;

/** A cell's text, or the dash when the helper had nothing to say. */
function orDash(value: string | number | undefined) {
  return value === undefined || value === "" || value === "--" ? (
    <NoValue />
  ) : (
    value
  );
}

/** What kind of interface it is, with the settings that qualify the kind. */
function interfaceKind(iface: NetworkInterface): string {
  return [
    interfaceTypeLabel(iface.type),
    iface.bond_mode,
    iface.type === "bridge" && iface.bridge_vlan_aware ? "VLAN aware" : "",
  ]
    .filter((part) => part !== undefined && part !== "")
    .join(" · ");
}

export function NetworkTab({
  clusterId,
  nodeName,
}: {
  clusterId: string;
  nodeName: string;
}) {
  const { t } = useTranslation("networks");
  const interfacesQuery = useNodeNetworkInterfacesLive(clusterId, nodeName);
  const networkInterfaces = interfacesQuery.data;
  // VRF and IPv4 forwarding are the node's from pve-manager 9.2.34.
  const nodeVersion =
    useClusterNodes(clusterId).data?.find((n) => n.name === nodeName)
      ?.pve_version ?? "";
  const vrfOffered = nodeOffersVRF(nodeVersion);
  const nodeOnline =
    useClusterNodes(clusterId).data?.find((n) => n.name === nodeName)
      ?.status === "online";
  const deleteIface = useDeleteNetworkInterface(clusterId, nodeName);
  const [editIface, setEditIface] = useState<NetworkInterface | null>(null);
  const [pendingDelete, setPendingDelete] = useState<NetworkInterface | null>(
    null,
  );
  // An interface's update route takes manage:network on the cluster, its
  // delete delete:network.
  const { canView, canManage, canDelete } = usePermissions();
  const canEdit = canManage("network");
  const canRemove = canDelete("network");
  const count = networkInterfaces?.length ?? 0;
  // Proxmox's grid has the column for every node and leaves it empty without
  // names; here it appears only when some interface has one.
  const showAltNames =
    networkInterfaces?.some((i) => (i.altnames?.length ?? 0) > 0) ?? false;

  return (
    <div className="space-y-4">
      <Panel
        flush
        title="Network interfaces"
        aside={
          count > 0
            ? `${String(count)} ${count === 1 ? "interface" : "interfaces"}, ${String(networkInterfaces?.filter((i) => i.active).length ?? 0)} up`
            : undefined
        }
        actions={
          <>
            <NetworkApplyRevertButtons
              clusterId={clusterId}
              nodeName={nodeName}
            />
            <CreateInterfaceDialog
              clusterId={clusterId}
              nodeName={nodeName}
              nodeVersion={nodeVersion}
            />
          </>
        }
      >
        {!networkInterfaces || networkInterfaces.length === 0 ? (
          <div className="px-[18px] pb-1">
            <QueryStateNotice
              query={interfacesQuery}
              subject="this node's network interfaces"
              empty="No network interfaces found."
              skeletonClassName="h-48 w-full"
            />
          </div>
        ) : (
          <Table className="whitespace-nowrap">
            <TableHeader>
              <TableRow>
                <TableHead>Interface</TableHead>
                {showAltNames && (
                  <TableHead>{t("interfaceForm.altNames")}</TableHead>
                )}
                <TableHead>State</TableHead>
                <TableHead>Autostart</TableHead>
                <TableHead>Ports</TableHead>
                <TableHead>Address</TableHead>
                <TableHead>Gateway</TableHead>
                {vrfOffered && (
                  <>
                    <TableHead className="hidden lg:table-cell">
                      {t("interfaceForm.vrf")}
                    </TableHead>
                    <TableHead>{t("interfaceForm.ipForward")}</TableHead>
                  </>
                )}
                <TableHead>MTU</TableHead>
                <TableHead>Comment</TableHead>
                <TableHead className="w-20" />
              </TableRow>
            </TableHeader>
            <TableBody>
              {networkInterfaces.map((iface) => (
                <TableRow key={iface.iface}>
                  <TableCell>
                    <div className="font-mono text-[13px]">{iface.iface}</div>
                    <div className="text-[12.5px] text-muted-foreground">
                      {interfaceKind(iface)}
                      {/* The VRF column is folded in here below lg. */}
                      {vrfOffered && iface.vrf && (
                        <span className="lg:hidden">
                          {` · ${t("interfaceForm.vrfInline", { vrf: iface.vrf })}`}
                        </span>
                      )}
                    </div>
                  </TableCell>
                  {showAltNames && (
                    <TableCell className="font-mono text-[12.5px]">
                      {orDash(iface.altnames?.join(", "))}
                    </TableCell>
                  )}
                  <TableCell>
                    <StateText tone={iface.active ? "ok" : "off"}>
                      {iface.active ? "Up" : "Down"}
                    </StateText>
                  </TableCell>
                  <TableCell
                    className={
                      iface.autostart ? undefined : "text-muted-foreground"
                    }
                  >
                    {iface.autostart ? "Yes" : "No"}
                  </TableCell>
                  <TableCell className="font-mono text-[12.5px]">
                    {orDash(interfacePorts(iface))}
                  </TableCell>
                  <TableCell className="font-mono text-[12.5px]">
                    {orDash(interfaceAddresses(iface))}
                  </TableCell>
                  <TableCell className="font-mono text-[12.5px]">
                    {orDash(interfaceGateways(iface))}
                  </TableCell>
                  {vrfOffered && (
                    <>
                      <TableCell className="hidden font-mono text-[12.5px] lg:table-cell">
                        {orDash(iface.vrf)}
                      </TableCell>
                      <TableCell>
                        {t(
                          FORWARD_LABEL_KEYS[
                            forwardChoiceOf(iface["ip-forward"])
                          ],
                        )}
                      </TableCell>
                    </>
                  )}
                  <TableCell className="tabular-nums">
                    {orDash(iface.mtu)}
                  </TableCell>
                  <TableCell className="min-w-[10rem] whitespace-normal text-muted-foreground">
                    {orDash(iface.comments)}
                  </TableCell>
                  <TableCell>
                    <div className="flex justify-end gap-1">
                      {/* Without manage:network it opens the form read-only:
                          the one place an interface's settings show. */}
                      <Button
                        aria-label={`${canEdit ? "Edit" : "View"} ${iface.iface}`}
                        variant="ghost"
                        size="icon"
                        className="h-7 w-7 text-muted-foreground"
                        onClick={() => {
                          setEditIface(iface);
                        }}
                      >
                        {canEdit ? (
                          <Pencil className="h-3.5 w-3.5" />
                        ) : (
                          <Eye className="h-3.5 w-3.5" />
                        )}
                      </Button>
                      {canRemove && (
                        <Button
                          aria-label={`Delete ${iface.iface}`}
                          variant="ghost"
                          size="icon"
                          className="h-7 w-7 text-muted-foreground hover:text-destructive"
                          onClick={() => {
                            setPendingDelete(iface);
                          }}
                          disabled={deleteIface.isPending}
                        >
                          <Trash2 className="h-3.5 w-3.5" />
                        </Button>
                      )}
                    </div>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        )}
      </Panel>

      <PendingNetworkChanges clusterId={clusterId} nodeName={nodeName} />

      {canView("node") && (
        <NodeHostsPanel
          clusterId={clusterId}
          nodeName={nodeName}
          online={nodeOnline}
          canEdit={canManage("node")}
        />
      )}

      {editIface && (
        <InterfaceFormDialog
          clusterId={clusterId}
          nodeName={nodeName}
          nodeVersion={nodeVersion}
          existing={editIface}
          readOnly={!canEdit}
          open
          onOpenChange={(open) => {
            if (!open) setEditIface(null);
          }}
        />
      )}

      <ConfirmInterfaceDeleteDialog
        target={pendingDelete}
        nodeName={nodeName}
        onClose={() => {
          setPendingDelete(null);
        }}
        onConfirm={(iface) => {
          deleteIface.mutate(iface.iface);
        }}
      />
    </div>
  );
}
