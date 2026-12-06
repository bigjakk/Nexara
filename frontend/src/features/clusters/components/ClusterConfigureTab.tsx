import { SectionNav } from "@/components/page/SectionNav";
import { ClusterGuestToolsTab } from "@/features/guest-tools/components/ClusterGuestToolsTab";
import {
  CONFIGURE_GROUPS,
  type ConfigureSection,
} from "../lib/configure-sections";
import { ClusterACMETab } from "./ClusterACMETab";
import { ClusterAccessTab } from "./ClusterAccessTab";
import { CustomCPUModelsSection } from "./CustomCPUModelsSection";
import { ClusterDRSTab } from "./ClusterDRSTab";
import { ClusterFirewallTab } from "./ClusterFirewallTab";
import { ClusterHATab } from "./ClusterHATab";
import { ClusterMetricServersTab } from "./ClusterMetricServersTab";
import { ClusterNetworksTab } from "./ClusterNetworksTab";
import { ClusterNotificationsTab } from "./ClusterNotificationsTab";
import { ClusterOptionsTab } from "./ClusterOptionsTab";
import { ClusterPoolsTab } from "./ClusterPoolsTab";
import { ClusterReplicationTab } from "./ClusterReplicationTab";
import { ClusterResourceMappingsTab } from "./ClusterResourceMappingsTab";

interface ClusterConfigureTabProps {
  clusterId: string;
  pveVersion: string;
  section: ConfigureSection;
  onSectionChange: (section: ConfigureSection) => void;
}

/**
 * The cluster's settings, in the shared grouped list (SectionNav). A setting
 * keeps its own sub-tabs, so the list is the only level this adds.
 */
export function ClusterConfigureTab({
  clusterId,
  pveVersion,
  section,
  onSectionChange,
}: ClusterConfigureTabProps) {
  return (
    <SectionNav
      groups={CONFIGURE_GROUPS}
      value={section}
      hrefFor={(value) => `?tab=${value}`}
      onSelect={onSectionChange}
      navLabel="Cluster settings"
      selectLabel="Cluster setting"
    >
      <SectionContent
        clusterId={clusterId}
        pveVersion={pveVersion}
        section={section}
      />
    </SectionNav>
  );
}

function SectionContent({
  clusterId,
  pveVersion,
  section,
}: {
  clusterId: string;
  pveVersion: string;
  section: ConfigureSection;
}) {
  switch (section) {
    case "options":
      return (
        <ClusterOptionsTab clusterId={clusterId} pveVersion={pveVersion} />
      );
    case "pools":
      return <ClusterPoolsTab clusterId={clusterId} />;
    case "mappings":
      return <ClusterResourceMappingsTab clusterId={clusterId} />;
    case "cpu-models":
      return (
        <CustomCPUModelsSection clusterId={clusterId} pveVersion={pveVersion} />
      );
    case "guest-tools":
      return <ClusterGuestToolsTab clusterId={clusterId} />;
    case "metric-servers":
      return <ClusterMetricServersTab clusterId={clusterId} />;
    case "notifications":
      return <ClusterNotificationsTab clusterId={clusterId} />;
    case "ha":
      return <ClusterHATab clusterId={clusterId} pveVersion={pveVersion} />;
    case "drs":
      return <ClusterDRSTab clusterId={clusterId} />;
    case "replication":
      return <ClusterReplicationTab clusterId={clusterId} />;
    case "networks":
      return <ClusterNetworksTab clusterId={clusterId} />;
    case "firewall":
      return <ClusterFirewallTab clusterId={clusterId} />;
    case "access":
      return <ClusterAccessTab clusterId={clusterId} />;
    case "certificates":
      return <ClusterACMETab clusterId={clusterId} />;
  }
}
