import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useCallback, useRef } from "react";
import { toast } from "sonner";
import i18n from "@/lib/i18n";
import { apiClient } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";
import type { PortalSnapshots } from "@/types/api";
import { refusalKey } from "../lib/refusal";

const PENDING_POLL_MS = 3_000;
/** How long the list is read fast after a rollback or a delete was accepted. */
const WATCH_MS = 60_000;

export const snapshotKeys = {
  list: (id: string) => ["portal", "snapshots", id] as const,
};

export const SNAPSHOT_ERRORS = [
  "snapshot_limit",
  "memory_not_allowed",
  "not_supported",
  "low_space",
  "unavailable",
  "machine_busy",
  "restore_running",
  "needs_provider",
  "machine_suspended",
  "machine_unavailable",
  "snapshot_failed",
  "snapshot_not_found",
  "config_changed",
  "too_many_requests",
  "not_newest",
  "provider_snapshot",
  "previous_tenure",
  "forbidden",
] as const;

/** Read every 3 s while a snapshot is pending, or just after one was changed. */
export function usePortalSnapshots(id: string) {
  const watchUntil = useRef(0);
  const query = useQuery({
    queryKey: snapshotKeys.list(id),
    queryFn: () =>
      apiClient.get<PortalSnapshots>(
        apiPath`/api/v1/portal/machines/${id}/snapshots`,
      ),
    staleTime: 0,
    refetchInterval: (q) =>
      q.state.data?.items.some((s) => s.pending) === true ||
      Date.now() < watchUntil.current
        ? PENDING_POLL_MS
        : false,
  });
  const watch = useCallback(() => {
    watchUntil.current = Date.now() + WATCH_MS;
  }, []);
  return { query, watch };
}

type Change =
  | { kind: "create"; description: string; memory: boolean }
  | { kind: "rollback"; name: string }
  | { kind: "delete"; name: string };

/** Take, roll back or delete; a failure is toasted once, in fixed words. */
export function usePortalSnapshotChange(id: string, onAccepted: () => void) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (c: Change) => {
      switch (c.kind) {
        case "create":
          return apiClient.post(
            apiPath`/api/v1/portal/machines/${id}/snapshots`,
            { description: c.description, memory: c.memory },
          );
        case "rollback":
          return apiClient.post(
            apiPath`/api/v1/portal/machines/${id}/snapshots/${c.name}/rollback`,
          );
        case "delete":
          return apiClient.delete(
            apiPath`/api/v1/portal/machines/${id}/snapshots/${c.name}`,
          );
      }
    },
    onSuccess: onAccepted,
    onError: (err) => {
      toast.error(
        i18n.t(`portal:snapshots.errors.${refusalKey(err, SNAPSHOT_ERRORS)}`),
      );
    },
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: snapshotKeys.list(id) });
    },
  });
}
