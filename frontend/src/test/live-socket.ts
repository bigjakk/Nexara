import { usePortalSocketStore } from "@/stores/portal-socket-store";
import { useWebSocketStore } from "@/stores/websocket-store";

/**
 * Stubs the live-event socket's connect and disconnect, which the app shell
 * calls, for a test that is not about the socket. Returns what puts them back.
 */
export function stubLiveSocket(): () => void {
  const { connect, disconnect } = useWebSocketStore.getState();
  useWebSocketStore.setState({
    connect: () => undefined,
    disconnect: () => undefined,
  });
  return () => {
    useWebSocketStore.setState({ connect, disconnect });
  };
}

/**
 * Delivers a frame on a portal socket channel the way the store does on a data
 * message: its time in lastFrameAt, then the payload to each listener.
 */
export function deliverPortalFrame(channel: string, payload: unknown): void {
  const { lastFrameAt, listeners } = usePortalSocketStore.getState();
  usePortalSocketStore.setState({
    lastFrameAt: new Map(lastFrameAt).set(channel, Date.now()),
  });
  listeners.get(channel)?.forEach((listener) => {
    listener(payload);
  });
}
