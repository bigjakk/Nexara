import { ZFSDetailDialog } from "@/components/zfs/ZFSDetailDialog";
import { usePBSZpoolDetail } from "./pbs-disks-queries";

/** PBS's pool Status window: the shared one over PBS's route. */
export function ZpoolDetailDialog({
  pbsId,
  name,
  onClose,
}: {
  pbsId: string;
  /** The pool shown; null keeps the dialog closed. */
  name: string | null;
  onClose: () => void;
}) {
  const query = usePBSZpoolDetail(pbsId, name ?? "");
  return <ZFSDetailDialog name={name} query={query} onClose={onClose} />;
}
