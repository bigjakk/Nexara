import { ZFSDetailDialog } from "@/components/zfs/ZFSDetailDialog";
import { useNodeZFSPoolDetail } from "../../api/cluster-queries";

/** A node's pool Status window: the shared one over the node's route. */
export function ZFSPoolDetailDialog({
  clusterId,
  nodeName,
  pool,
  onClose,
}: {
  clusterId: string;
  nodeName: string;
  /** The pool shown; null keeps the dialog closed. */
  pool: string | null;
  onClose: () => void;
}) {
  const query = useNodeZFSPoolDetail(clusterId, nodeName, pool ?? "");
  return <ZFSDetailDialog name={pool} query={query} onClose={onClose} />;
}
