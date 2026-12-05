import { AptHistoryView } from "@/features/apt-history/components/AptHistoryView";
import { PBSPrivilegeNotice } from "../components/PBSPrivilegeNotice";
import { missingNeeds, usePBSProbe } from "../api/pbs-server-queries";
import { isPBSRefusal } from "../lib/refusal";

/**
 * The server's Update History: PBS's apt transactions, the node's view with the
 * server as its host. The Terminal log needs Sys.Audit on /system/log, not on /
 * like the rest, so it is hidden while the probe says the token lacks it.
 */
export function UpdateHistoryTab({ pbsId }: { pbsId: string }) {
  const probe = usePBSProbe(pbsId);
  const noTermLog = missingNeeds(probe.data).some(
    (need) => need.id === "update-history-termlog",
  );
  return (
    <AptHistoryView
      host={{ kind: "pbs", pbsId }}
      termLog={!noTermLog}
      notice={(error) =>
        isPBSRefusal(error) ? <PBSPrivilegeNotice error={error} /> : null
      }
    />
  );
}
