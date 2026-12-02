import { NodeAptRepositories } from "@/features/clusters/components/NodeAptRepositories";
import { PBSPrivilegeNotice } from "../components/PBSPrivilegeNotice";
import { usePBSServerCan } from "../hooks/usePBSServerCan";
import { isPBSRefusal } from "../lib/refusal";

/**
 * The server's Repositories: PBS's APT repository panel. A change needs
 * Sys.Modify on / and a digest, which the panel sends back from its read.
 */
export function RepositoriesTab({ pbsId }: { pbsId: string }) {
  const can = usePBSServerCan(pbsId);
  return (
    <NodeAptRepositories
      host={{ kind: "pbs", pbsId }}
      canManage={can.server("manage", "pbs")}
      notice={(error) =>
        isPBSRefusal(error) ? <PBSPrivilegeNotice error={error} /> : null
      }
    />
  );
}
