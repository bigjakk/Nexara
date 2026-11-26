import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Check, RotateCcw } from "lucide-react";
import { Button } from "@/components/ui/button";
import { ConfirmDeleteDialog } from "@/components/ConfirmDeleteDialog";
import { usePermissions } from "@/hooks/usePermissions";
import {
  useApplyNetworkConfig,
  useNodeNetworkPending,
  useRevertNetworkConfig,
} from "../api/network-queries";
import { PendingNetworkDiff } from "./PendingNetworkChanges";

/**
 * Revert and Apply Config for one node's pending network configuration, each
 * behind a confirmation. Both act on every pending change, whoever made it:
 * Apply (PUT /nodes/{node}/network, pve-manager PVE/API2/Network.pm
 * reload_network_config) moves interfaces.new over interfaces and runs
 * `ifreload -a`; Revert (DELETE, revert_network_changes) deletes
 * interfaces.new.
 *
 * As in Proxmox's Network view, both are off while the node reports no
 * pending changes, and until it has answered. A read that failed leaves them
 * on, and the confirmation says it could not see what is pending.
 */
export function NetworkApplyRevertButtons({
  clusterId,
  nodeName,
}: {
  clusterId: string;
  nodeName: string;
}) {
  const { t } = useTranslation("networks");
  const apply = useApplyNetworkConfig(clusterId, nodeName);
  const revert = useRevertNetworkConfig(clusterId, nodeName);
  const changes = useNodeNetworkPending(clusterId, nodeName);
  const [pending, setPending] = useState<"apply" | "revert" | null>(null);
  // Both the apply and the revert route take manage:network on the cluster.
  const canManage = usePermissions().canManage("network");

  if (!canManage) return null;

  // A failed re-read leaves the last answer in data; it no longer holds. Both
  // are also off until the first answer is in.
  const noneReported = !changes.isError && changes.data?.pending === false;
  const off = changes.isPending || noneReported;
  const noneTitle = noneReported ? t("pendingNetworkChanges.none") : undefined;

  return (
    <>
      <Button
        variant="outline"
        size="sm"
        onClick={() => {
          setPending("revert");
        }}
        disabled={revert.isPending || off}
        title={noneTitle}
      >
        <RotateCcw className="h-4 w-4" />
        Revert
      </Button>
      <Button
        variant="outline"
        size="sm"
        onClick={() => {
          setPending("apply");
        }}
        disabled={apply.isPending || off}
        title={noneTitle}
      >
        <Check className="h-4 w-4" />
        Apply config
      </Button>
      <ConfirmDeleteDialog
        target={pending}
        onClose={() => {
          setPending(null);
        }}
        onConfirm={(change) => {
          if (change === "apply") apply.mutate();
          else revert.mutate();
        }}
        title={(change) =>
          change === "apply"
            ? `Apply the pending network changes on ${nodeName}?`
            : `Discard the pending network changes on ${nodeName}?`
        }
        description={(change) => (
          <>
            <span className="block">
              {change === "apply"
                ? `Proxmox makes every pending change to the network configuration of ${nodeName} live, including any made outside Nexara, and reloads its network. If a change is wrong — an address, a gateway, the ports of a bridge or bond — ${nodeName} can lose its network connection, Nexara's included, and need fixing from its console.`
                : `Proxmox discards every pending change to the network configuration of ${nodeName}, including any made outside Nexara. The running network does not change. Discarded changes cannot be got back: to redo one, make it again.`}
            </span>
            {changes.isError && (
              <span className="mt-2 block text-destructive">
                {t("pendingNetworkChanges.unreadable")}
              </span>
            )}
            {change === "apply" &&
              !changes.isError &&
              changes.data?.pending && (
                <PendingNetworkDiff diff={changes.data.diff} className="mt-2" />
              )}
          </>
        )}
        confirmLabel={(change) =>
          change === "apply" ? "Apply config" : "Revert"
        }
      />
    </>
  );
}
