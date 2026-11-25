import { useSSHConfigured } from "@/features/rolling-updates/api/rolling-update-queries";
import { useAuth } from "@/hooks/useAuth";
import { isPVEAtLeast, PVE_FEATURES } from "@/lib/pve-version";

/**
 * Whether HA node maintenance can be offered on a node of this cluster, and
 * how it is set. Proxmox VE 9.3 takes it through its API; an older cluster
 * only through the ha-manager command, which Nexara runs over SSH, so there it
 * needs the cluster's SSH credential. Either way it takes manage:node, and the
 * SSH check is sent only when it decides.
 */
export function useNodeMaintenanceAccess(
  clusterId: string,
  clusterPveVersion: string,
): { available: boolean; viaAPI: boolean } {
  const { canManage } = useAuth();
  const canNode = canManage("node");
  const viaAPI = isPVEAtLeast(
    clusterPveVersion,
    PVE_FEATURES.NODE_MAINTENANCE_API,
  );
  const ssh = useSSHConfigured(clusterId, canNode && !viaAPI);
  // Could not check: offered all the same, and the action says if it fails.
  return {
    available: canNode && (viaAPI || ssh.configured || ssh.unknown),
    viaAPI,
  };
}
