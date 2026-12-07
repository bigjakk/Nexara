import { DetailField } from "@/components/DetailField";
import { DefGrid, Panel } from "@/components/page/Panel";
import { Skeleton } from "@/components/ui/skeleton";
import { useClusterTotem, useQDeviceStatus } from "../api/cluster-info-queries";

/**
 * The cluster's name, configuration version and node count, as Proxmox's
 * Cluster Information shows them, and the QDevice's status when one is
 * configured (Proxmox's own screen has none).
 */
export function ClusterInformation({
  clusterId,
  nodeCount,
}: {
  clusterId: string;
  /** The corosync nodes listed; undefined while they are not read. */
  nodeCount: number | undefined;
}) {
  const totem = useClusterTotem(clusterId);
  const qdevice = useQDeviceStatus(clusterId);
  const name = totem.data?.cluster_name;
  const version = totem.data?.config_version;
  const q = qdevice.data;
  const hasQDevice = q !== undefined && Object.keys(q).length > 0;

  return (
    <>
      {/* A standalone node has no totem: the join info already says so. */}
      {totem.isLoading && <Skeleton className="h-16 w-full" />}
      {name !== undefined && (
        <Panel title="Cluster information">
          <DefGrid>
            <DetailField label="Cluster name">{name}</DetailField>
            <DetailField label="Config version" variant="mono">
              {String(version ?? "-")}
            </DetailField>
            <DetailField label="Number of nodes" variant="mono">
              {nodeCount === undefined ? "-" : String(nodeCount)}
            </DetailField>
          </DefGrid>
        </Panel>
      )}
      {hasQDevice && (
        <Panel title="QDevice" aside="The external vote of this cluster">
          <DefGrid>
            <DetailField label="State">{q.state ?? "-"}</DetailField>
            <DetailField label="QNetd host" variant="mono">
              {q.qnetd_host ?? "-"}
            </DetailField>
            <DetailField label="Algorithm">{q.algorithm ?? "-"}</DetailField>
            <DetailField label="Tie-breaker">
              {q.tie_breaker ?? "-"}
            </DetailField>
            <DetailField label="Model">{q.model ?? "-"}</DetailField>
            <DetailField label="Echo reply">{q.echo_reply ?? "-"}</DetailField>
            <DetailField label="Last poll call">
              {q.last_poll_call ?? "-"}
            </DetailField>
          </DefGrid>
        </Panel>
      )}
    </>
  );
}
