import { ClusterHistoryButton } from "@/features/history/components/ClusterHistoryButton";
import { clusterHistories } from "@/features/history/lib/cluster-histories";
import { DirMappingsCard } from "@/features/mappings/components/DirMappingsCard";
import { PCIMappingsCard } from "@/features/mappings/components/PCIMappingsCard";
import { USBMappingsCard } from "@/features/mappings/components/USBMappingsCard";
import {
  isPVEAtLeast,
  isPVEVersionKnown,
  PVE_FEATURES,
} from "@/lib/pve-version";
import { useCluster } from "../api/cluster-queries";

interface ClusterResourceMappingsTabProps {
  clusterId: string;
}

/**
 * The cluster's Proxmox resource mappings: the named host devices a VM can
 * pass through by mapping rather than by raw hardware address. A mapping is
 * the only way Nexara can: qemu-server lets nobody but root@pam set a raw
 * device, and Nexara connects with an API token.
 */
export function ClusterResourceMappingsTab({
  clusterId,
}: ClusterResourceMappingsTabProps) {
  // Directory mappings exist from the release that has virtiofs (8.4); a
  // release not known is offered them.
  const release = useCluster(clusterId).data?.pve_version ?? "";
  const offersDirectories =
    !isPVEVersionKnown(release) || isPVEAtLeast(release, PVE_FEATURES.VIRTIOFS);
  return (
    <div className="space-y-4">
      <p className="flex flex-wrap items-center gap-x-1 text-sm text-muted-foreground">
        Named host devices and directories a VM can use. A mapping is the only
        way Nexara can attach a device.
        <ClusterHistoryButton
          history={clusterHistories.mappings(clusterId)}
          title="resource mappings"
        />
      </p>
      <USBMappingsCard clusterId={clusterId} />
      <PCIMappingsCard clusterId={clusterId} />
      {offersDirectories && <DirMappingsCard clusterId={clusterId} />}
    </div>
  );
}
