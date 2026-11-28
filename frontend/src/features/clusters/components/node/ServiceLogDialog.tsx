import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { useClusterNodes } from "../../api/cluster-queries";
import { SyslogTab } from "./NodeSyslogTab";

/**
 * One service's system log, as Proxmox's Service System Log opens it
 * (widget-toolkit node/ServiceView.js): the journal view preset to the
 * service's unit, or the syslog reader filtered to the service on a node older
 * than pve-manager 9.2.4. The node's version is the node list's, which the
 * page has already read; the log waits for it, so an older node is never sent
 * the journal's filters.
 */
export function ServiceLogDialog({
  clusterId,
  nodeName,
  service,
  onClose,
}: {
  clusterId: string;
  nodeName: string;
  /** The service whose log is open; null, the dialog is closed. */
  service: string | null;
  onClose: () => void;
}) {
  const nodes = useClusterNodes(service === null ? "" : clusterId);
  const pveVersion =
    nodes.data?.find((n) => n.name === nodeName)?.pve_version ?? "";
  return (
    <Dialog
      open={service !== null}
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      {service !== null && (
        <DialogContent className="max-w-5xl">
          <DialogHeader>
            <DialogTitle>System log: {service}</DialogTitle>
          </DialogHeader>
          {!nodes.isPending && (
            <SyslogTab
              clusterId={clusterId}
              nodeName={nodeName}
              pveVersion={pveVersion}
              service={service}
            />
          )}
        </DialogContent>
      )}
    </Dialog>
  );
}
