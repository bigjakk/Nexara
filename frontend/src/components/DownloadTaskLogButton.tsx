import { useTranslation } from "react-i18next";
import { Download } from "lucide-react";
import { Button } from "@/components/ui/button";
import { useDownloadTaskLog } from "@/features/tasks/api/tasks-queries";

/**
 * Proxmox's task viewer Download, once the task has stopped: its whole log as
 * a file of Proxmox's name, built from Nexara's log pages
 * (features/tasks/lib/task-log-download.ts).
 */
export function DownloadTaskLogButton({
  clusterId,
  upid,
  stopped,
}: {
  clusterId: string;
  upid: string;
  /** Whether the task has ended: Proxmox offers the file only then. */
  stopped: boolean;
}) {
  const { t } = useTranslation("common");
  const download = useDownloadTaskLog();
  if (!stopped || !clusterId || !upid) {
    return null;
  }
  return (
    <Button
      variant="outline"
      size="sm"
      disabled={download.isPending}
      onClick={(e) => {
        e.stopPropagation();
        download.mutate({ clusterId, upid });
      }}
    >
      <Download className="mr-1 h-3 w-3" />
      {t("download")}
    </Button>
  );
}
