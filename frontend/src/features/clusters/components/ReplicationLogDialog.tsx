import { useTranslation } from "react-i18next";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { TaskLogSection } from "@/components/TaskLogSection";
import { useReplicationLog } from "@/features/replication/api/replication-queries";

/**
 * Proxmox's Replication Log (grid/Replication.js showLog): a job's log on the
 * node that runs it, which holds the last run only, kept current while open.
 */
export function ReplicationLogDialog({
  clusterId,
  jobId,
  node,
  onClose,
}: {
  clusterId: string;
  jobId: string;
  /** The node that reported the job's status, which holds its log. */
  node: string;
  onClose: () => void;
}) {
  const { t } = useTranslation("clusters");
  const query = useReplicationLog(clusterId, jobId, node);
  const lines = query.data?.items;
  // Lines before the first one shown, when the log is longer than a page.
  const hidden = (lines?.[0]?.n ?? 1) - 1;
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DialogContent className="max-w-3xl">
        <DialogHeader>
          <DialogTitle>
            {t("clusterReplicationTab.logTitle", { id: jobId })}
          </DialogTitle>
          <DialogDescription>
            {t("clusterReplicationTab.logDescription", { node })}
          </DialogDescription>
        </DialogHeader>
        <TaskLogSection
          lines={lines}
          isLoading={query.isLoading}
          isError={query.isError}
          followEnd
          unavailableText={t("clusterReplicationTab.logNever")}
          failedText={t("clusterReplicationTab.logFailed")}
        />
        {hidden > 0 && (
          <p className="text-xs text-muted-foreground">
            {t("clusterReplicationTab.logCut", { count: hidden })}
          </p>
        )}
      </DialogContent>
    </Dialog>
  );
}
