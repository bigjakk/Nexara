import { TerminalSquare } from "lucide-react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import { usePBSServers } from "@/features/backup/api/backup-queries";
import {
  PBS_FEATURES,
  pbsOffers,
  usePBSVersion,
} from "@/features/backup/lib/pbs-version";
import { openConsole } from "@/features/console/lib/open-console";

/**
 * Shell, in the server page's header: PBS's login prompt on the host, in the
 * floating console. PBS gives an API token a shell from 4.0.20; before that
 * the button says why it is off.
 */
export function PBSShellButton({ pbsId }: { pbsId: string }) {
  const { t } = useTranslation("console");
  const { data: servers } = usePBSServers();
  const name = servers?.find((srv) => srv.id === pbsId)?.name ?? "";
  const offered = pbsOffers(
    usePBSVersion(pbsId),
    PBS_FEATURES.SHELL_FOR_TOKENS,
  );

  return (
    <Button
      variant="outline"
      size="sm"
      disabled={!offered}
      title={offered ? undefined : t("pbsShell.tooOld")}
      onClick={(e) => {
        openConsole(
          {
            clusterID: "",
            node: "localhost",
            type: "pbs_shell",
            pbsServerId: pbsId,
            guestName: name,
          },
          { ctrlKey: e.ctrlKey, metaKey: e.metaKey },
        );
      }}
    >
      <TerminalSquare className="h-4 w-4" />
      {t("pbsShell.shell")}
      {!offered && <span className="sr-only">{t("pbsShell.tooOld")}</span>}
    </Button>
  );
}
