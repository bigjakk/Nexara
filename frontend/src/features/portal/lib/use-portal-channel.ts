import { useEffect, useRef, useState } from "react";
import { usePortalSocketStore } from "@/stores/portal-socket-store";

/**
 * How long a channel may go without a frame and still count as live. The server
 * sends every room at least every 30 s while it has news to relay
 * (internal/ws/portal_feed.go), so a quiet minute and more means the feed is not
 * reaching this page: it polls again.
 */
export const PORTAL_FRAME_STALE_MS = 75_000;

/**
 * Holds the portal's live socket open while the caller is mounted: the portal's
 * frame, and a console in a browser tab of its own.
 */
export function usePortalSocket(): void {
  const connect = usePortalSocketStore((s) => s.connect);
  const disconnect = usePortalSocketStore((s) => s.disconnect);
  useEffect(() => {
    connect();
    return () => {
      disconnect();
    };
  }, [connect, disconnect]);
}

/**
 * Follows one portal socket channel while the caller is mounted: each frame goes
 * to onFrame. Returns whether the channel is live — the socket connected, the
 * server confirmed the channel, and a frame came within PORTAL_FRAME_STALE_MS —
 * which is when the caller stops polling. Every caller on a channel reads the
 * same last frame time, so one mounted later is live at once. `channel` null
 * follows nothing.
 */
export function usePortalChannel(
  channel: string | null,
  onFrame: (payload: unknown) => void,
): boolean {
  const subscribe = usePortalSocketStore((s) => s.subscribe);
  const unsubscribe = usePortalSocketStore((s) => s.unsubscribe);
  const connected = usePortalSocketStore((s) => s.status === "connected");
  const confirmed = usePortalSocketStore(
    (s) => channel !== null && s.confirmed.has(channel),
  );
  const lastFrame = usePortalSocketStore((s) =>
    channel === null ? undefined : s.lastFrameAt.get(channel),
  );
  // The frame time whose window ran out, so the one before the next frame.
  const [expired, setExpired] = useState<number | undefined>(undefined);
  const latest = useRef(onFrame);
  useEffect(() => {
    latest.current = onFrame;
  });

  useEffect(() => {
    if (channel === null) return;
    const listener = (payload: unknown) => {
      latest.current(payload);
    };
    subscribe(channel, listener);
    return () => {
      unsubscribe(channel, listener);
    };
  }, [channel, subscribe, unsubscribe]);

  useEffect(() => {
    if (lastFrame === undefined) return;
    const timer = setTimeout(
      () => {
        setExpired(lastFrame);
      },
      Math.max(0, lastFrame + PORTAL_FRAME_STALE_MS - Date.now()),
    );
    return () => {
      clearTimeout(timer);
    };
  }, [lastFrame]);

  const fresh = lastFrame !== undefined && expired !== lastFrame;
  return connected && confirmed && fresh;
}
