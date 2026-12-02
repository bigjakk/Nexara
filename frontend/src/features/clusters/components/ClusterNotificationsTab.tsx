import { useTranslation } from "react-i18next";
import { useAuth } from "@/hooks/useAuth";
import { useAccessUsers } from "@/features/access/api/access-queries";
import { ClusterHistoryButton } from "@/features/history/components/ClusterHistoryButton";
import { clusterHistories } from "@/features/history/lib/cluster-histories";
import {
  NotificationsView,
  pveNotifySource,
  type NotifySource,
} from "@/features/proxmox-notifications";
import {
  PVE_FEATURES,
  PVE_NODE_FEATURES,
  everyNodeAtLeast,
  isPVEAtLeast,
  isPVEVersionKnown,
} from "@/lib/pve-version";
import { useCluster, useClusterNodes } from "../api/cluster-queries";

interface ClusterNotificationsTabProps {
  clusterId: string;
}

/** Proxmox's own notification targets and matchers (Datacenter, Notifications). Not Nexara's alert channels. */
export function ClusterNotificationsTab({
  clusterId,
}: ClusterNotificationsTabProps) {
  const { t } = useTranslation("proxmox-notifications");
  const { canManage } = useAuth();
  const version = useCluster(clusterId).data?.pve_version ?? "";
  const nodes = useClusterNodes(clusterId);
  // Only the editor suggests users; an empty id leaves the read off.
  const users = useAccessUsers(canManage("cluster") ? clusterId : "");

  // The API came with 8.1; a release not known yet is asked anyway.
  const tooOld =
    isPVEVersionKnown(version) &&
    !isPVEAtLeast(version, PVE_FEATURES.NOTIFICATIONS);
  const source: NotifySource = pveNotifySource(
    clusterId,
    {
      webhook:
        !isPVEVersionKnown(version) ||
        isPVEAtLeast(version, PVE_FEATURES.NOTIFY_WEBHOOK),
      expressions:
        (!isPVEVersionKnown(version) ||
          isPVEAtLeast(version, PVE_FEATURES.NOTIFICATIONS)) &&
        everyNodeAtLeast(
          (nodes.data ?? []).map((n) => n.pve_version),
          PVE_NODE_FEATURES.NOTIFY_MATCH_EXPRESSION,
        ),
      defaultMailAuthor: "Proxmox VE",
    },
    canManage("cluster"),
  );

  return (
    <div className="space-y-4">
      <p className="px-1 text-sm text-muted-foreground">{t("aside")}</p>
      {tooOld ? (
        <p className="px-1 text-sm">{t("needsVersion")}</p>
      ) : (
        <NotificationsView
          source={source}
          history={{
            section: (
              <ClusterHistoryButton
                history={clusterHistories.notifications(clusterId)}
                title={t("title")}
              />
            ),
            target: (name) => (
              <ClusterHistoryButton
                history={clusterHistories.notificationTarget(clusterId, name)}
                title={name}
              />
            ),
            matcher: (name) => (
              <ClusterHistoryButton
                history={clusterHistories.notificationMatcher(clusterId, name)}
                title={name}
              />
            ),
          }}
          userIds={users.data?.map((u) => u.userid)}
          identity={clusterId}
        />
      )}
    </div>
  );
}
