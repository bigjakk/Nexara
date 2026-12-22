import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import i18n from "@/lib/i18n";
import { apiClient } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";
import { errorsHandledLocally } from "@/hooks/useSaveOutcome";
import type {
  PortalBackupSchedule,
  PortalRestoreAccepted,
  PortalRestoreCheck,
  PortalBackups,
} from "@/types/api";
import { refusalKey } from "../lib/refusal";
import { restoreIsOpen } from "../lib/machine-state";
import { portalKeys } from "./portal-queries";

/** How often the list is read while backups are being checked or a restore is open. */
const BACKUPS_POLL_MS = 15_000;
/** How often it is read while a backup of the machine runs, or one is being deleted. */
const BACKUP_RUNNING_POLL_MS = 5_000;

export const backupKeys = {
  list: (id: string) => ["portal", "backups", id] as const,
  schedule: (id: string) => ["portal", "backup-schedule", id] as const,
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
  "backups_off",
  "backup_running",
  "backups_unavailable_now",
  "too_many_backups",
  "backups_busy",
  "not_portal_backup",
  "backup_protected",
  "backup_deleting",
  "stop_first",
  "stopped_backup",
  "no_live_backups",
  "forbidden",
  "too_many_requests",
] as const;

/** A refusal of Back up now, Delete or the schedule: needs_provider reads as the backups' own hold. */
export function madeErrorText(err: unknown): string {
  const key = refusalKey(err, BACKUP_ERRORS);
  return i18n.t(
    `portal:backups.errors.${key === "needs_provider" ? "backup_held" : key}`,
  );
}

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
    refetchInterval: (q) => {
      const d = q.state.data;
      if (
        d?.own_backups?.running != null ||
        d?.backups.some((b) => b.status === "deleting") === true
      ) {
        return BACKUP_RUNNING_POLL_MS;
      }
      return (d?.checking_count ?? 0) > 0 || restoreIsOpen(d?.restore)
        ? BACKUPS_POLL_MS
        : false;
    },
  });
}

/** Back up now, accepting stopped_backup or not. The tab settles a refusal. */
export function usePortalBackupNow(id: string) {
  const qc = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: (acceptStopped: boolean) =>
      apiClient.post(apiPath`/api/v1/portal/machines/${id}/backups`, {
        accept_stopped: acceptStopped,
      }),
    onSuccess: () => {
      toast.success(i18n.t("portal:backups.madeStarted"));
    },
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: backupKeys.list(id) });
    },
  });
}

/** Deletes a backup made in the portal. */
export function usePortalBackupDelete(id: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (backupId: string) =>
      apiClient.delete(
        apiPath`/api/v1/portal/machines/${id}/backups/${backupId}`,
      ),
    onSuccess: () => {
      toast.success(i18n.t("portal:backups.deleteStarted"));
    },
    onError: (err) => {
      toast.error(madeErrorText(err));
    },
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: backupKeys.list(id) });
    },
  });
}

export function usePortalBackupSchedule(id: string) {
  return useQuery({
    queryKey: backupKeys.schedule(id),
    queryFn: () =>
      apiClient.get<PortalBackupSchedule>(
        apiPath`/api/v1/portal/machines/${id}/backup-schedule`,
      ),
    staleTime: 0,
  });
}

/** Sets the schedule (UTC); the answer replaces the cached one. */
export function usePortalBackupScheduleSave(id: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (body: {
      schedule: PortalBackupSchedule["schedule"];
      weekday: number;
      hour: number;
    }) =>
      apiClient.put<PortalBackupSchedule>(
        apiPath`/api/v1/portal/machines/${id}/backup-schedule`,
        body,
      ),
    onSuccess: (data) => {
      qc.setQueryData(backupKeys.schedule(id), data);
      toast.success(i18n.t("portal:backups.scheduleSaved"));
    },
    onError: (err) => {
      toast.error(madeErrorText(err));
    },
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
