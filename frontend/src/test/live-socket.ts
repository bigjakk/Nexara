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
