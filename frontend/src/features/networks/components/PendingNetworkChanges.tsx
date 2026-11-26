import { useTranslation } from "react-i18next";
import { Panel } from "@/components/page/Panel";
import { cn } from "@/lib/utils";
import { useNodeNetworkPending } from "../api/network-queries";

/**
 * A node's staged network configuration, as Proxmox's diff of interfaces.new
 * against the running one. A block <code> rather than a <pre>, so it can also
 * sit inside a confirmation's description paragraph.
 */
export function PendingNetworkDiff({
  diff,
  className,
}: {
  diff: string;
  className?: string;
}) {
  return (
    <code
      className={cn(
        "block max-h-40 overflow-auto whitespace-pre rounded bg-muted p-2 font-mono text-xs text-foreground",
        className,
      )}
    >
      {diff}
    </code>
  );
}

/**
 * The node's pending network changes, shown only while it has some, as
 * Proxmox's Network view shows them under "Pending changes".
 */
export function PendingNetworkChanges({
  clusterId,
  nodeName,
}: {
  clusterId: string;
  nodeName: string;
}) {
  const { t } = useTranslation("networks");
  const { data, isError } = useNodeNetworkPending(clusterId, nodeName);
  // As Proxmox's view: a failed read hides the panel, even over an older answer.
  if (isError || !data?.pending) return null;
  return (
    <Panel
      title={t("pendingNetworkChanges.title")}
      aside={t("pendingNetworkChanges.hint")}
    >
      <PendingNetworkDiff diff={data.diff} className="max-h-80" />
    </Panel>
  );
}
