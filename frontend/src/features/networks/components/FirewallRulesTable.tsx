import { useTranslation } from "react-i18next";
import { FirewallRulesGrid } from "./FirewallRulesGrid";

/** The cluster's rule set, on its Firewall tab. */
export function FirewallRulesTable({ clusterId }: { clusterId: string }) {
  const { t } = useTranslation("networks");
  return (
    <FirewallRulesGrid
      target={{ ruleSet: "cluster", clusterId, id: "" }}
      title={t("firewallRulesTable.clusterRules")}
      subject={t("firewallRulesTable.theClusterFirewallRules")}
    />
  );
}
