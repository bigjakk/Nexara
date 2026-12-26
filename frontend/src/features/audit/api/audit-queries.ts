import { useQuery } from "@tanstack/react-query";
import { apiClient } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";
import { useRefreshInterval } from "@/lib/refresh-interval";

export interface AuditLogEntry {
  id: string;
  cluster_id: string | null;
  user_id: string;
  resource_type: string;
  resource_id: string;
  action: string;
  details: string;
  created_at: string;
  source: string;
  user_email: string;
  user_display_name: string;
  // True when that account has been deleted since: the two above are what they
  // were then, bare. The client writes "(deleted)" itself, with userLabel.
  user_removed: boolean;
  // The account the entry was about, when it is not the one who made it: whom a
  // machine was shared with, whose 2FA was reset. Absent for none, or a reader
  // without view:user.
  target_user_email?: string;
  target_user_display_name?: string;
  cluster_name: string;
  // True when cluster_id names a cluster that no longer exists: the entry keeps
  // the id it was written with, and cluster_name is the name the cluster had
  // (empty if none was kept), bare. The client writes "(removed)" itself, with
  // auditClusterLabel.
  cluster_removed: boolean;
  resource_vmid: number;
  resource_name: string;
  // Server-authoritative task status for UPID-bearing entries (Nexara tasks).
  // Absent for non-task or external entries.
  task_status?: string;
  task_exit_status?: string;
  task_progress?: number;
  // The feed's filing (task_recorded) entries: the filed task's own row's
  // source, "filed" until whoever ran the task takes the row over. Absent when
  // the row is gone.
  recorded_task_source?: string;
}

export function useRecentActivity() {
  const refetchInterval = useRefreshInterval(120_000);
  return useQuery({
    queryKey: ["recent-activity"],
    queryFn: () =>
      apiClient.list<AuditLogEntry>(apiPath`/api/v1/audit-log/recent`),
    refetchInterval,
  });
}
