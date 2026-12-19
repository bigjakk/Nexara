import { useMutation, useQuery } from "@tanstack/react-query";
import { toast } from "sonner";
import i18n from "@/lib/i18n";
import { apiClient } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";
import type { PortalPasswordMethod } from "@/types/api";
import { refusalKey } from "../lib/refusal";

export const PASSWORD_ERRORS = [
  "invalid_username",
  "invalid_password",
  "agent_unavailable",
  "unavailable",
  "not_supported",
  "password_failed",
  "too_many_resets",
  "restore_running",
  "machine_suspended",
  "machine_unavailable",
  "forbidden",
] as const;

/** What a reset would use now. */
export function usePortalPasswordMethod(id: string) {
  return useQuery({
    queryKey: ["portal", "password", id] as const,
    queryFn: () =>
      apiClient.get<{ method: PortalPasswordMethod }>(
        apiPath`/api/v1/portal/machines/${id}/password`,
      ),
    // The answer is the machine's state now; a reset is not a read to cache.
    staleTime: 0,
  });
}

/**
 * Resets a password. Its variables hold the password, so they are dropped as
 * soon as the call settles, and a failure names a code only.
 */
export function usePortalPasswordReset(id: string) {
  const m = useMutation({
    gcTime: 0,
    mutationFn: (v: { username: string; password: string }) =>
      apiClient.post<{ method: PortalPasswordMethod }>(
        apiPath`/api/v1/portal/machines/${id}/password`,
        v,
      ),
    onSuccess: () => {
      toast.success(i18n.t("portal:settings.doneAgent"));
    },
    onError: (err) => {
      toast.error(
        i18n.t(`portal:settings.errors.${refusalKey(err, PASSWORD_ERRORS)}`),
      );
    },
    onSettled: () => {
      setTimeout(() => {
        m.reset();
      }, 0);
    },
  });
  return m;
}
