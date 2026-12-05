import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { apiClient } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";
import { useRefreshInterval } from "@/lib/refresh-interval";
import { errorsHandledLocally } from "@/hooks/useSaveOutcome";

/** What GET …/vms/:id/agent/:command answers: the agent's own result. */
export interface GuestAgentRead<T> {
  running: boolean;
  result?: T;
}

/** The read-only agent commands the Overview card uses (qemu-ga's shapes). */
export interface GuestFilesystem {
  name: string;
  mountpoint: string;
  type: string;
  "used-bytes"?: number;
  "total-bytes"?: number;
}

export interface GuestUser {
  user: string;
  domain?: string;
  "login-time": number;
}

export interface GuestTimezone {
  zone: string;
  offset: number;
}

export interface GuestAgentResults {
  "get-fsinfo": GuestFilesystem[];
  "get-users": GuestUser[];
  "get-timezone": GuestTimezone;
  "fsfreeze-status": "thawed" | "frozen";
  ping: Record<string, never>;
}

/**
 * One agent read. An agent that blocks the command (qemu-ga --block-rpcs) is
 * a failed query, not a failed card: the caller shows the row only when there
 * is data, and the failure is not retried.
 */
export function useGuestAgentRead<C extends keyof GuestAgentResults>(
  clusterId: string,
  vmId: string,
  command: C,
  enabled: boolean,
) {
  const refetchInterval = useRefreshInterval(30_000);
  return useQuery({
    queryKey: ["clusters", clusterId, "vms", vmId, "agent", command],
    queryFn: () =>
      apiClient.get<GuestAgentRead<GuestAgentResults[C]>>(
        apiPath`/api/v1/clusters/${clusterId}/vms/${vmId}/agent/${command}`,
      ),
    enabled: enabled && clusterId.length > 0 && vmId.length > 0,
    retry: false,
    refetchInterval,
  });
}

/** The agent commands that change the guest and take no parameter. */
export type GuestAgentActionCommand =
  | "fsfreeze-freeze"
  | "fsfreeze-thaw"
  | "fstrim"
  | "shutdown"
  | "suspend-disk"
  | "suspend-hybrid"
  | "suspend-ram";

/** One agent action; a failure is the app's toast, and the card re-reads after it. */
export function useGuestAgentAction(clusterId: string, vmId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (command: GuestAgentActionCommand) =>
      apiClient.post<GuestAgentRead<unknown>>(
        apiPath`/api/v1/clusters/${clusterId}/vms/${vmId}/agent/${command}`,
      ),
    onSettled: () =>
      queryClient.invalidateQueries({
        queryKey: ["clusters", clusterId, "vms", vmId, "agent"],
      }),
  });
}

export interface SetGuestPasswordRequest {
  username: string;
  password: string;
  crypted: boolean;
}

/**
 * Set a guest user's password. gcTime 0: the mutation cache drops the
 * variables, which hold the password, the moment nothing observes it; the
 * dialog also resets the mutation when it closes.
 */
export function useSetGuestUserPassword(clusterId: string, vmId: string) {
  return useMutation({
    ...errorsHandledLocally,
    gcTime: 0,
    mutationFn: (body: SetGuestPasswordRequest) =>
      apiClient.post<{ status: string }>(
        apiPath`/api/v1/clusters/${clusterId}/vms/${vmId}/agent/set-user-password`,
        body,
      ),
  });
}
