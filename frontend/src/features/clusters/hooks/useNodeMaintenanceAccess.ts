import { useSSHConfigured } from "@/features/rolling-updates/api/rolling-update-queries";
import { useAuth } from "@/hooks/useAuth";
import {
  everyNodeAtLeast,
  PVE_FEATURES,
  releaseMayHave,
} from "@/lib/pve-version";

/**
 * Whether HA node maintenance can be offered on a node of this cluster, and
 * how it is set. Proxmox VE 9.2.33 takes it through its API; an older cluster
 * only through the ha-manager command, which Nexara runs over SSH, so there it
 * needs the cluster's SSH credential. Either way it takes manage:node, and the
 * SSH check is sent only when it decides. The call has no proxyto, so every
 * node must be at 9.2.33 for the API to be sure: one below it keeps the SSH check.
 */
export function useNodeMaintenanceAccess(
  clusterId: string,
  clusterPveVersion: string,
  nodeVersions: readonly string[],
): { available: boolean; viaAPI: boolean } {
  const { canManage } = useAuth();
  const canNode = canManage("node");
  const viaAPI =
    releaseMayHave(clusterPveVersion, PVE_FEATURES.NODE_MAINTENANCE_API) &&
    everyNodeAtLeast(nodeVersions, PVE_FEATURES.NODE_MAINTENANCE_API);
  const ssh = useSSHConfigured(clusterId, canNode && !viaAPI);
  // Could not check: offered all the same, and the action says if it fails.
  return {
    available: canNode && (viaAPI || ssh.configured || ssh.unknown),
    viaAPI,
  };
}
