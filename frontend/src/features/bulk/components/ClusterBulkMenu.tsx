import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Layers } from "lucide-react";

import { Button } from "@/components/ui/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { useAuth } from "@/hooks/useAuth";
import { PVE_NODE_FEATURES, everyNodeAtLeast } from "@/lib/pve-version";
import type { NodeResponse } from "@/types/api";
import { actionKey, type BulkAction } from "../lib/bulk-filters";
import { BulkActionDialog } from "./BulkActionDialog";

const ACTIONS: readonly BulkAction[] = [
  "startall",
  "stopall",
  "suspendall",
  "migrateall",
];

/**
 * The cluster header's Bulk actions (Proxmox's Datacenter menu): the node's
 * window over every guest of the cluster. It needs the datacenter API on every
 * node, and an execute grant for a kind of guest (suspend takes VMs only).
 */
export function ClusterBulkMenu({
  clusterId,
  clusterPveVersion,
  nodes,
}: {
  clusterId: string;
  clusterPveVersion: string;
  nodes: readonly NodeResponse[];
}) {
  const { t } = useTranslation("clusters");
  const { canExecute } = useAuth();
  const [action, setAction] = useState<BulkAction | null>(null);

  const online = nodes.filter((n) => n.status === "online");
  const items = ACTIONS.filter((a) =>
    a === "suspendall"
      ? canExecute("vm")
      : a === "migrateall"
        ? online.length > 1
        : true,
  );
  if (
    !(canExecute("vm") || canExecute("container")) ||
    !everyNodeAtLeast(
      nodes.map((n) => n.pve_version),
      PVE_NODE_FEATURES.CLUSTER_BULK_ACTIONS,
    )
  ) {
    return null;
  }

  return (
    <>
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <Button variant="outline" size="sm" className="gap-1.5">
            <Layers className="h-4 w-4" />
            {t("bulkActions.menu")}
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end">
          {items.map((a) => (
            <DropdownMenuItem
              key={a}
              onClick={() => {
                setAction(a);
              }}
            >
              {t(`bulkActions.${actionKey(a, null)}`)}
            </DropdownMenuItem>
          ))}
        </DropdownMenuContent>
      </DropdownMenu>
      {action !== null && (
        <BulkActionDialog
          clusterId={clusterId}
          clusterPveVersion={clusterPveVersion}
          node={null}
          nodePveVersion=""
          otherNodes={online.map((n) => n.name)}
          action={action}
          onClose={() => {
            setAction(null);
          }}
        />
      )}
    </>
  );
}
