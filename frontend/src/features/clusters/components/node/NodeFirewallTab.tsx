import { useState } from "react";

import { Button } from "@/components/ui/button";
import { FirewallLogView } from "@/features/networks/components/FirewallLogView";
import { FirewallRulesGrid } from "@/features/networks/components/FirewallRulesGrid";

export function FirewallTab({
  clusterId,
  nodeName,
}: {
  clusterId: string;
  nodeName: string;
}) {
  const [showLog, setShowLog] = useState(false);

  return (
    <div className="space-y-4">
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

      {/* Read only while shown, as Proxmox's log view. */}
      {showLog && (
        <FirewallLogView clusterId={clusterId} node={nodeName} scope="node" />
      )}
    </div>
  );
}
