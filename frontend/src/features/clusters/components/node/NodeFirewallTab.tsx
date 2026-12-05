import { useState } from "react";
import { CircleAlert } from "lucide-react";
import { useTranslation } from "react-i18next";

import { Button } from "@/components/ui/button";
import { FirewallLogView } from "@/features/networks/components/FirewallLogView";
import { FirewallRulesGrid } from "@/features/networks/components/FirewallRulesGrid";
import { useNodeFirewallOptions } from "../../api/node-firewall-queries";
import { NodeFirewallOptionsCard } from "./NodeFirewallOptionsCard";

export function FirewallTab({
  clusterId,
  nodeName,
}: {
  clusterId: string;
  nodeName: string;
}) {
  const { t } = useTranslation("networks");
  const [showLog, setShowLog] = useState(false);
  const options = useNodeFirewallOptions(clusterId, nodeName).data;

  return (
    <div className="space-y-4">
      {options?.enable === false && (
        <p className="flex items-center gap-2 text-sm text-amber-700 dark:text-amber-400">
          <CircleAlert className="h-4 w-4 shrink-0" />
          {t("nodeFirewall.off")}
        </p>
      )}
      {/* Adding, editing and moving a node's rule take manage:network and
          deleting one delete:network (not :node). */}
      <FirewallRulesGrid
        target={{ ruleSet: "node", clusterId, id: nodeName }}
        title="Firewall rules"
        subject="this node's firewall rules"
        actions={
          <Button
            variant="ghost"
            size="sm"
            aria-expanded={showLog}
            onClick={() => {
              setShowLog(!showLog);
            }}
          >
            {showLog ? "Hide log" : "Show log"}
          </Button>
        }
      />

      <NodeFirewallOptionsCard clusterId={clusterId} nodeName={nodeName} />

      {/* Read only while shown, as Proxmox's log view. */}
      {showLog && (
        <FirewallLogView clusterId={clusterId} node={nodeName} scope="node" />
      )}
    </div>
  );
}
