import { useTranslation } from "react-i18next";
import { FileText, Loader2 } from "lucide-react";
import { Button } from "@/components/ui/button";
import { useDownloadPBSReport } from "./status-queries";

/**
 * PBS's System Report as a download: it is built on the spot, which can take a
 * minute, so the button waits. It holds the server's configuration, so it takes
 * manage:pbs (the caller's gate).
 */
export function PBSReportButton({ pbsId }: { pbsId: string }) {
  const { t } = useTranslation("pbs-server");
  const report = useDownloadPBSReport(pbsId);
  return (
    <Button
      variant="outline"
      size="sm"
      className="gap-1.5"
      disabled={report.isPending}
      onClick={() => {
        report.mutate();
      }}
    >
      {report.isPending ? (
        <Loader2 className="h-3.5 w-3.5 animate-spin" />
      ) : (
        <FileText className="h-3.5 w-3.5" />
      )}
      {t("status.report.button")}
    </Button>
  );
}
