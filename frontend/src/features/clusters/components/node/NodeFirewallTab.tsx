import { useState } from "react";

import { Panel } from "@/components/page/Panel";
import { QueryStateNotice } from "@/components/QueryStateNotice";
import { Button } from "@/components/ui/button";
import { FirewallRulesGrid } from "@/features/networks/components/FirewallRulesGrid";
import { useNodeFirewallLog } from "../../api/cluster-queries";

export function FirewallTab({
  clusterId,
  nodeName,
}: {
  clusterId: string;
  nodeName: string;
}) {
  const [showLog, setShowLog] = useState(false);
  const logQuery = useNodeFirewallLog(clusterId, nodeName);
  const logEntries = logQuery.data;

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

      {showLog && (
        <Panel title="Firewall log">
          {!logEntries || logEntries.length === 0 ? (
            <QueryStateNotice
              query={logQuery}
              subject="this node's firewall log"
              empty="No log entries."
              skeletonClassName="h-32 w-full"
            />
          ) : (
            <div className="max-h-[400px] overflow-auto rounded-md bg-foreground/[0.05] p-3">
              <pre className="text-xs leading-relaxed">
                {logEntries.map((entry) => (
                  <div key={entry.n}>{entry.t}</div>
                ))}
              </pre>
            </div>
          )}
        </Panel>
      )}
    </div>
  );
}
