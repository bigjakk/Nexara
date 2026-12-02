import { useTranslation } from "react-i18next";
import { PackageUpdatesCard } from "@/components/apt/PackageUpdatesCard";
import {
  PBS_FEATURES,
  pbsOffers,
  usePBSVersion,
} from "@/features/backup/lib/pbs-version";
import { PBSPrivilegeNotice } from "../components/PBSPrivilegeNotice";
import { PBSTaskBanner } from "../components/PBSTaskBanner";
import { usePBSServerCan } from "../hooks/usePBSServerCan";
import { isPBSRefusal } from "../lib/refusal";

/**
 * The server's Updates: PBS's pending packages with Refresh and Package
 * versions. PBS's own Upgrade opens a root shell, which Nexara's token cannot,
 * so the tab says where to upgrade.
 */
export function UpdatesTab({ pbsId }: { pbsId: string }) {
  const { t } = useTranslation("pbs-server");
  const can = usePBSServerCan(pbsId);
  const version = usePBSVersion(pbsId);
  return (
    <PackageUpdatesCard
      host={{ kind: "pbs", pbsId }}
      canManage={can.server("manage", "pbs")}
      // The call is newer than the rest of the panel (provisional floor); a
      // server that lacks it answers "not offered" whatever the floor says.
      changelogsOffered={pbsOffers(version, PBS_FEATURES.UPDATE_CHANGELOGS)}
      taskBanner={(upid, onDone) => (
        <PBSTaskBanner pbsId={pbsId} upid={upid} onDone={onDone} />
      )}
      notice={(error) =>
        isPBSRefusal(error) ? <PBSPrivilegeNotice error={error} /> : null
      }
    >
      <p className="px-[18px] pt-3 text-sm text-muted-foreground">
        {t("admin.updates.upgradeNote")}
      </p>
    </PackageUpdatesCard>
  );
}
