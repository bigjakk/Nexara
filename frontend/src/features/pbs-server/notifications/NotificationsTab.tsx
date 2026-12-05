import { useTranslation } from "react-i18next";
import {
  PBS_FEATURES,
  pbsOffers,
  usePBSVersion,
} from "@/features/backup/lib/pbs-version";
import {
  NotificationsView,
  pbsNotifySource,
  useNotifyTargets,
} from "@/features/proxmox-notifications";
import { PBSPrivilegeNotice } from "../components/PBSPrivilegeNotice";
import { usePBSServerCan } from "../hooks/usePBSServerCan";
import { isPBSRefusal } from "../lib/refusal";

/**
 * The server's Notifications: PBS's targets and matchers, the cluster's view on
 * the server's own routes. Webhooks are offered from 3.2.13 and matcher
 * expressions from 4.2.10, and PBS's mail author default names the host.
 */
export function NotificationsTab({ pbsId }: { pbsId: string }) {
  const { t } = useTranslation("proxmox-notifications");
  const version = usePBSVersion(pbsId);
  const can = usePBSServerCan(pbsId);
  const source = pbsNotifySource(
    pbsId,
    {
      webhook: pbsOffers(version, PBS_FEATURES.NOTIFY_WEBHOOK),
      expressions: pbsOffers(version, PBS_FEATURES.NOTIFY_MATCH_EXPRESSION),
      defaultMailAuthor: "Proxmox Backup Server - $hostname",
    },
    can.server("manage", "pbs"),
  );
  // The same read the view makes: one request, and a refusal shows PBS's
  // sentence with the privilege the token needs instead of a bare failure.
  const targets = useNotifyTargets(source);
  if (isPBSRefusal(targets.error)) {
    return <PBSPrivilegeNotice error={targets.error} />;
  }
  return (
    <div className="space-y-4">
      <p className="px-1 text-sm text-muted-foreground">{t("pbsAside")}</p>
      <NotificationsView source={source} identity={pbsId} />
    </div>
  );
}
