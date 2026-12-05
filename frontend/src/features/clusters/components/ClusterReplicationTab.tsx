import { ReplicationJobsPanel } from "./ReplicationJobsPanel";

export function ClusterReplicationTab({ clusterId }: { clusterId: string }) {
  return <ReplicationJobsPanel clusterId={clusterId} />;
}
