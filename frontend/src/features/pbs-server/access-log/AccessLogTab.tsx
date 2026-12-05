import { AccessLogView } from "@/features/access-log/components/AccessLogView";
import { PBSPrivilegeNotice } from "../components/PBSPrivilegeNotice";
import { isPBSRefusal } from "../lib/refusal";

/**
 * The server's Access Log: PBS's API access log, the node's view with the
 * server as its host. A refused read shows PBS's sentence with the privilege
 * Nexara's token needs (Sys.Audit on /system/log).
 */
export function AccessLogTab({ pbsId }: { pbsId: string }) {
  return (
    <AccessLogView
      host={{ kind: "pbs", pbsId }}
      notice={(error) =>
        isPBSRefusal(error) ? <PBSPrivilegeNotice error={error} /> : null
      }
    />
  );
}
