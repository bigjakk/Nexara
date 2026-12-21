import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import i18n from "@/lib/i18n";
import { apiClient, ApiClientError } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";
import { useAuthStore } from "@/stores/auth-store";
import type {
  PortalAddresses,
  PortalConsoleToken,
  PortalMachine,
  PortalMachineDetail,
  PortalMe,
} from "@/types/api";
import { powerDef, type PowerAction } from "../lib/power";
import { usePortalChannel } from "../lib/use-portal-channel";
import { portalMachineChannel, portalMachinesChannel } from "./portal-socket";

// The portal's polls are part of how it works (the plan's 15 s list, 5 s
// machine, 2 s after a power request), so they keep literals rather than
// scaling with the staff's refresh preference. They run only while the page's
// socket channel is not live (PORTAL-LIVE-PLAN.md): the socket pushes the same
// answers as they change.
const LIST_POLL_MS = 15_000;
const MACHINE_POLL_MS = 5_000;
const ADDRESSES_POLL_MS = 30_000;
export const POWER_POLL_FAST_MS = 2_000;

export const portalKeys = {
  me: ["portal", "me"] as const,
  machines: ["portal", "machines"] as const,
  machine: (id: string) => ["portal", "machine", id] as const,
  addresses: (id: string) => ["portal", "addresses", id] as const,
};

export function usePortalMe() {
  return useQuery({
    queryKey: portalKeys.me,
    queryFn: () => apiClient.get<PortalMe>(apiPath`/api/v1/portal/me`),
    staleTime: 60_000,
  });
}

/** The signed-in person's id, which names their socket channels. */
function useUserId(): string | null {
  return useAuthStore((s) => s.user?.id ?? null);
}

export function usePortalMachines() {
  const qc = useQueryClient();
  const userId = useUserId();
  const live = usePortalChannel(
    userId === null ? null : portalMachinesChannel(userId),
    (payload) => {
      qc.setQueryData<PortalMachine[]>(
        portalKeys.machines,
        payload as PortalMachine[],
      );
    },
  );
  return useQuery({
    queryKey: portalKeys.machines,
    queryFn: () =>
      apiClient.list<PortalMachine>(apiPath`/api/v1/portal/machines`),
    refetchInterval: live ? false : LIST_POLL_MS,
  });
}

/**
 * `fast`: a power request is out, so while the machine is not pushed it is read
 * every 2 s. Pushed, the power task's end arrives as a frame.
 */
export function usePortalMachine(id: string, fast: boolean) {
  const qc = useQueryClient();
  const userId = useUserId();
  const live = usePortalChannel(
    userId === null ? null : portalMachineChannel(userId, id),
    (payload) => {
      qc.setQueryData<PortalMachineDetail>(
        portalKeys.machine(id),
        payload as PortalMachineDetail,
      );
    },
  );
  return useQuery({
    queryKey: portalKeys.machine(id),
    queryFn: () =>
      apiClient.get<PortalMachineDetail>(
        apiPath`/api/v1/portal/machines/${id}`,
      ),
    refetchInterval: live ? false : fast ? POWER_POLL_FAST_MS : MACHINE_POLL_MS,
  });
}

/** Read apart from the machine: the guest agent can be slow to answer. */
export function usePortalAddresses(id: string, enabled: boolean) {
  return useQuery({
    queryKey: portalKeys.addresses(id),
    queryFn: () =>
      apiClient.get<PortalAddresses>(
        apiPath`/api/v1/portal/machines/${id}/addresses`,
      ),
    enabled,
    refetchInterval: ADDRESSES_POLL_MS,
  });
}

const POWER_ERRORS = [
  "already_running",
  "already_stopped",
  "machine_busy",
  "restore_running",
  "needs_provider",
  "machine_paused",
  "not_supported",
  "machine_suspended",
  "machine_unavailable",
  "forbidden",
  "power_failed",
] as const;

/** The server's refusal in our words; never the server's own text. */
export function powerErrorKey(err: unknown): string {
  const code = err instanceof ApiClientError ? err.body.error : "";
  return (POWER_ERRORS as readonly string[]).includes(code) ? code : "other";
}

/** Sends one power request. Its failure is reported here, once, in fixed words. */
export function usePortalPower(id: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (action: PowerAction) => {
      const def = powerDef(action);
      return apiClient.post(
        apiPath`/api/v1/portal/machines/${id}/power/${def.route}`,
        def.body,
      );
    },
    onError: (err) => {
      toast.error(i18n.t(`portal:power.errors.${powerErrorKey(err)}`));
    },
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: portalKeys.machine(id) });
      void qc.invalidateQueries({ queryKey: portalKeys.machines });
      // A reboot is too short to change the machine's state, so the password form's
      // answer is reset too: it asks again, and its recheck for the agent starts over.
      void qc.resetQueries({ queryKey: ["portal", "password", id] });
    },
  });
}

/**
 * Mints the console's short-lived token. Deliberately a plain call, not a
 * query or a mutation: the token must not sit in a cache. The caller opens one
 * socket with it and drops it.
 */
export function mintPortalConsoleToken(
  id: string,
): Promise<PortalConsoleToken> {
  return apiClient.post<PortalConsoleToken>(
    apiPath`/api/v1/portal/machines/${id}/console-token`,
  );
}
