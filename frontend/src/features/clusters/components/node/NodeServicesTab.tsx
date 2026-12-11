import { usePermissions } from "@/hooks/usePermissions";
import { TaskProgressBanner } from "@/features/vms/components/TaskProgressBanner";
import { ServicesPanel } from "./ServicesPanel";

// Proxmox refuses to stop these: the stop task dies with "refusing to stop
// essential service!" (pve-manager PVE/API2/Services.pm $essential_services).
// They can still be restarted.
const UNSTOPPABLE_SERVICES: ReadonlySet<string> = new Set([
  "pveproxy",
  "pvedaemon",
  "pve-cluster",
]);

export function ServicesTab({
  clusterId,
  nodeName,
}: {
  clusterId: string;
  nodeName: string;
}) {
  const { canManage } = usePermissions();
  return (
    <ServicesPanel
      host={{ kind: "pve-node", clusterId, node: nodeName }}
      startOnly={UNSTOPPABLE_SERVICES}
      // Proxmox's own Restart sends reload (pve-manager node/Config.js
      // restartCommand), which falls back to a restart for a service that
      // cannot reload.
      restartCommand="reload"
      // Start, Restart and Stop take manage:node; without it the list is read-only.
      canAct={canManage("node")}
      // A service's System log reads the node's syslog, which needs manage:node too.
      canReadLog={canManage("node")}
      // A service action is a task: the list is read again when it ends, as
      // Proxmox's view follows it, not when it is only queued.
      taskBanner={(upid, onDone) => (
        <TaskProgressBanner
          clusterId={clusterId}
          upid={upid}
          onComplete={onDone}
        />
      )}
    />
  );
}
