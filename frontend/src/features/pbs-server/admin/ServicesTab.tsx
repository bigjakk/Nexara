import { ServicesPanel } from "@/features/clusters/components/node/ServicesPanel";
import { PBSPrivilegeNotice } from "../components/PBSPrivilegeNotice";
import { PBSTaskBanner } from "../components/PBSTaskBanner";
import { usePBSServerCan } from "../hooks/usePBSServerCan";
import { isPBSRefusal } from "../lib/refusal";

// PBS's startOnlyServices (www/ServerAdministration.js): they can be
// restarted, never stopped. PBS itself refuses to stop proxmox-backup.
const START_ONLY: ReadonlySet<string> = new Set([
  "syslog",
  "proxmox-backup",
  "proxmox-backup-proxy",
]);

/**
 * The server's Services: PBS's service view. Restart sends reload, "to avoid
 * disruptions" as PBS's own page does, and a service action is a task PBS runs.
 */
export function ServicesTab({ pbsId }: { pbsId: string }) {
  const can = usePBSServerCan(pbsId);
  return (
    <ServicesPanel
      host={{ kind: "pbs", pbsId }}
      startOnly={START_ONLY}
      restartCommand="reload"
      canAct={can.server("manage", "pbs")}
      canReadLog={can.server("manage", "pbs")}
      notice={(error) =>
        isPBSRefusal(error) ? <PBSPrivilegeNotice error={error} /> : null
      }
      taskBanner={(upid, onDone) => (
        <PBSTaskBanner pbsId={pbsId} upid={upid} onDone={onDone} />
      )}
    />
  );
}
