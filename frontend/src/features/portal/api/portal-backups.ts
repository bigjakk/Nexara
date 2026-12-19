import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import i18n from "@/lib/i18n";
import { apiClient } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";
import { errorsHandledLocally } from "@/hooks/useSaveOutcome";
import type {
  PortalRestoreAccepted,
  PortalRestoreCheck,
  PortalBackups,
} from "@/types/api";
import { refusalKey } from "../lib/refusal";
import { restoreIsOpen } from "../lib/machine-state";
import { portalKeys } from "./portal-queries";

/** How often the list is read while backups are being checked or a restore is open. */
const BACKUPS_POLL_MS = 15_000;

export const backupKeys = {
  list: (id: string) => ["portal", "backups", id] as const,
};

export const BACKUP_ERRORS = [
  "backup_not_found",
  "machine_running",
  "machine_busy",
  "restore_running",
  "changed_since_backup",
  "provider_snapshots",
  "needs_provider",
  "unavailable_now",
  "backup_unavailable",
  "confirm_mismatch",
  "too_many_restores",
  "restores_busy",
  "check_failed",
  "machine_suspended",
  "machine_unavailable",
  "forbidden",
  "too_many_requests",
] as const;

/** A refusal in the portal's own sentence, never the server's. */
export function backupErrorText(err: unknown): string {
  return i18n.t(`portal:backups.errors.${refusalKey(err, BACKUP_ERRORS)}`);
}

export function usePortalBackups(id: string) {
  return useQuery({
    queryKey: backupKeys.list(id),
    queryFn: () =>
      apiClient.get<PortalBackups>(
        apiPath`/api/v1/portal/machines/${id}/backups`,
      ),
    staleTime: 0,
    refetchInterval: (q) =>
      (q.state.data?.checking_count ?? 0) > 0 ||
      restoreIsOpen(q.state.data?.restore)
        ? BACKUPS_POLL_MS
        : false,
  });
}

/** Asks whether a backup can be restored now; changes nothing. */
export function usePortalRestoreCheck(id: string) {
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: (backupId: string) =>
      apiClient.post<PortalRestoreCheck>(
        apiPath`/api/v1/portal/machines/${id}/backups/${backupId}/check`,
      ),
  });
}

/** Starts a restore; the dialog shows a refusal itself, a late one is toasted by the caller. */
export function usePortalRestore(id: string) {
  const qc = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: (v: { backupId: string; confirmName: string }) =>
      apiClient.post<PortalRestoreAccepted>(
        apiPath`/api/v1/portal/machines/${id}/backups/${v.backupId}/restore`,
        { confirm_name: v.confirmName },
      ),
    onSuccess: () => {
      toast.success(i18n.t("portal:backups.started"));
    },
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: portalKeys.machine(id) });
      void qc.invalidateQueries({ queryKey: portalKeys.machines });
      void qc.invalidateQueries({ queryKey: backupKeys.list(id) });
    },
  });
}
