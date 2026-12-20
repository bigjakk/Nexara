import { apiClient } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";

/**
 * Mints the portal socket's 60-second token. A plain call, not a query: the
 * token must not sit in a cache. The socket store opens one socket with it.
 */
export function mintPortalSocketToken(): Promise<{
  token: string;
  expires_in: number;
}> {
  return apiClient.post<{ token: string; expires_in: number }>(
    apiPath`/api/v1/portal/ws-token`,
  );
}

/** A person's machine list, pushed (internal/ws/portal_socket.go). */
export function portalMachinesChannel(userId: string): string {
  return `portal:${userId}:machines`;
}

/** One machine as the person sees it, pushed. */
export function portalMachineChannel(
  userId: string,
  machineId: string,
): string {
  return `portal:${userId}:machine:${machineId}`;
}
