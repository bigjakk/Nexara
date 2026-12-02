import { useMemo } from "react";
import { usePermissions } from "@/hooks/usePermissions";
import { usePBSServers } from "@/features/backup/api/backup-queries";

/** What the caller may do on one PBS server, for the tabs, cards and buttons. */
export interface PBSServerCan {
  /**
   * On the server's cluster, or instance-wide when it is standalone: the rule
   * requirePBSPerm and requirePBSHostPerm apply on the server.
   */
  server: (action: string, resource: string) => boolean;
  /** Instance-wide. */
  global: (action: string, resource: string) => boolean;
  /** On any cluster, or instance-wide. */
  any: (action: string, resource: string) => boolean;
}

/**
 * The caller's grants on a PBS server, computed once by the page and the
 * Backup page. A PBS server's routes take their grant on the cluster it is
 * attached to, and install-wide when it is standalone. Until the server is
 * listed it is read as standalone, the stricter of the two.
 */
export function usePBSServerCan(pbsId: string): PBSServerCan {
  const { hasPermission, hasGlobalPermission } = usePermissions();
  const { data: servers } = usePBSServers();
  const bound = servers?.find((srv) => srv.id === pbsId)?.cluster_id != null;
  return useMemo(
    () => ({
      server: bound ? hasPermission : hasGlobalPermission,
      global: hasGlobalPermission,
      any: hasPermission,
    }),
    [bound, hasPermission, hasGlobalPermission],
  );
}
