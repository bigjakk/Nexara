import type { ReactNode } from "react";
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { usePBSNodeStatus } from "@/features/backup/api/backup-queries";
import type { HostRef } from "@/lib/host-ref";
import { useClusterNodes } from "../../api/cluster-queries";
import { SyslogTab } from "./NodeSyslogTab";

/**
 * One service's system log, as Proxmox's Service System Log opens it
 * (widget-toolkit node/ServiceView.js): the journal view preset to the
 * service's unit, or the syslog reader filtered to the service on a host older
 * than the journal's filters (pve-manager 9.2.4, PBS 4.2.3). The host's version
 * is the node list's for a node, which the page has already read, and the
 * server's own for PBS; the log waits for it, so an older host is never sent
 * the journal's filters.
 */
export function ServiceLogDialog({
  host,
  service,
  onClose,
  notice,
}: {
  host: HostRef;
  /** The service whose log is open; null, the dialog is closed. */
  service: string | null;
  onClose: () => void;
  notice?: ((error: unknown) => ReactNode) | undefined;
}) {
  const open = service !== null;
  // Only the host's own kind is read: an empty id leaves the other disabled.
  const nodes = useClusterNodes(
    open && host.kind === "pve-node" ? host.clusterId : "",
  );
  const pbs = usePBSNodeStatus(open && host.kind === "pbs" ? host.pbsId : "");
  const waiting = host.kind === "pve-node" ? nodes.isPending : pbs.isPending;
  const version =
    host.kind === "pve-node"
      ? (nodes.data?.find((n) => n.name === host.node)?.pve_version ?? "")
      : pbs.data
        ? `${pbs.data.version}.${pbs.data.release}`
        : "";
  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!next) onClose();
      }}
    >
      {service !== null && (
        <DialogContent className="max-w-5xl">
          <DialogHeader>
            <DialogTitle>System log: {service}</DialogTitle>
          </DialogHeader>
          {!waiting && (
            <SyslogTab
              host={host}
              version={version}
              service={service}
              notice={notice}
            />
          )}
        </DialogContent>
      )}
    </Dialog>
  );
}
