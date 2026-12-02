import { useTranslation } from "react-i18next";
import { Skeleton } from "@/components/ui/skeleton";
import { usePBSNodeStatus } from "@/features/backup/api/backup-queries";
import { SyslogTab as HostSyslogTab } from "@/features/clusters/components/node/NodeSyslogTab";
import { PBSPrivilegeNotice } from "../components/PBSPrivilegeNotice";
import { isPBSRefusal } from "../lib/refusal";

/**
 * The server's Syslog: PBS's journal view, structured from PBS 4.2.3 and the
 * plain syslog reader before it. The view waits for the server's version, so a
 * server older than the filters is never sent them.
 */
export function SyslogTab({ pbsId }: { pbsId: string }) {
  const { t } = useTranslation("pbs-server");
  const status = usePBSNodeStatus(pbsId);
  if (status.isPending) {
    return <Skeleton className="h-64 w-full" aria-label={t("admin.loading")} />;
  }
  const version = status.data
    ? `${status.data.version}.${status.data.release}`
    : "";
  return (
    <HostSyslogTab
      host={{ kind: "pbs", pbsId }}
      version={version}
      notice={(error) =>
        isPBSRefusal(error) ? <PBSPrivilegeNotice error={error} /> : null
      }
    />
  );
}
