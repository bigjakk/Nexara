import { useState } from "react";
import { useTranslation } from "react-i18next";
import {
  MoreHorizontal,
  Play,
  RotateCw,
  ScrollText,
  Square,
  Trash2,
} from "lucide-react";
import { Button } from "@/components/ui/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { ServiceLogDialog } from "@/features/clusters/components/node/ServiceLogDialog";
import { usePermissions } from "@/hooks/usePermissions";
import type { CephServiceAction, CephServiceKind } from "../types/ceph";
import { CEPH_SERVICE_TYPE } from "../lib/ceph-service";
import { CephServiceActionDialog } from "./CephServiceActionDialog";

interface CephServiceMenuProps {
  clusterId: string;
  kind: CephServiceKind;
  /** The daemon's id (its Name in the list). */
  name: string;
  /** The node running it; the menu offers nothing without one. */
  host: string;
  /** Its state in the list: Start for "stopped" or "unknown", Stop for any other. */
  state: string | undefined;
}

/**
 * The row menu of one monitor, manager or metadata server, as Proxmox's
 * service lists offer it: Start while it is stopped or unknown, Stop unless it
 * is stopped, Restart always, Destroy, and its journal. Every action asks first.
 */
export function CephServiceMenu({
  clusterId,
  kind,
  name,
  host,
  state,
}: CephServiceMenuProps) {
  const { t } = useTranslation("ceph");
  const { canManage, canView } = usePermissions();
  const [action, setAction] = useState<CephServiceAction | null>(null);
  const [logOpen, setLogOpen] = useState(false);

  const canAct = canManage("ceph") && host !== "";
  const canLog = canView("node") && host !== "";
  if (!canAct && !canLog) return null;

  const stopped = state === "stopped";
  const startable = stopped || state === "unknown";
  const type = CEPH_SERVICE_TYPE[kind];
  return (
    <>
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <Button variant="ghost" size="icon" className="h-8 w-8">
            <MoreHorizontal className="h-4 w-4" />
            <span className="sr-only">
              {t("services.actions", { name: `${type}.${name}` })}
            </span>
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end">
          {canAct && startable && (
            <DropdownMenuItem
              onSelect={() => {
                setAction("start");
              }}
            >
              <Play className="mr-2 h-4 w-4" />
              {t("services.start")}
            </DropdownMenuItem>
          )}
          {canAct && !stopped && (
            <DropdownMenuItem
              onSelect={() => {
                setAction("stop");
              }}
            >
              <Square className="mr-2 h-4 w-4" />
              {t("services.stop")}
            </DropdownMenuItem>
          )}
          {canAct && (
            <DropdownMenuItem
              onSelect={() => {
                setAction("restart");
              }}
            >
              <RotateCw className="mr-2 h-4 w-4" />
              {t("services.restart")}
            </DropdownMenuItem>
          )}
          {canAct && (
            <DropdownMenuItem
              className="text-destructive focus:text-destructive"
              onSelect={() => {
                setAction("destroy");
              }}
            >
              <Trash2 className="mr-2 h-4 w-4" />
              {t("services.destroy")}
            </DropdownMenuItem>
          )}
          {canAct && canLog && <DropdownMenuSeparator />}
          {canLog && (
            <DropdownMenuItem
              onSelect={() => {
                setLogOpen(true);
              }}
            >
              <ScrollText className="mr-2 h-4 w-4" />
              {t("services.syslog")}
            </DropdownMenuItem>
          )}
        </DropdownMenuContent>
      </DropdownMenu>
      <CephServiceActionDialog
        clusterId={clusterId}
        kind={kind}
        name={name}
        host={host}
        action={action}
        onClose={() => {
          setAction(null);
        }}
      />
      <ServiceLogDialog
        host={{ kind: "pve-node", clusterId, node: host }}
        service={logOpen ? `ceph-${type}@${name}` : null}
        onClose={() => {
          setLogOpen(false);
        }}
      />
    </>
  );
}
