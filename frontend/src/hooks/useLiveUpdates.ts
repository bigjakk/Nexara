import { useEffect } from "react";
import { useEventInvalidation } from "@/hooks/useEventInvalidation";
import { useAuthStore } from "@/stores/auth-store";
import { useWebSocketStore } from "@/stores/websocket-store";

/**
 * The event hub's socket, open while the calling page is mounted, and the cache
 * invalidation its events drive for `clusterIds` (keep the array's identity
 * stable: a new one resubscribes). AppShell runs it for the whole app; a
 * console in a browser tab of its own runs it for its cluster, so a guest's
 * power-on reaches its parked console within seconds rather than a poll.
 * An account that holds no permission at all (a portal user) opens none: the
 * hub would refuse it everything, and each socket costs a slot of its cap.
 */
export function useLiveUpdates(clusterIds: string[]): void {
  const connect = useWebSocketStore((s) => s.connect);
  const disconnect = useWebSocketStore((s) => s.disconnect);

  const holdsNothing = useAuthStore(
    (s) =>
      s.user !== null && s.user.role !== "admin" && s.permissions.length === 0,
  );

  useEffect(() => {
    if (holdsNothing) return;
    connect();
    return () => {
      disconnect();
    };
  }, [connect, disconnect, holdsNothing]);

  useEventInvalidation(clusterIds);
}
