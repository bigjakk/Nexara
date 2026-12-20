import { create } from "zustand";
import {
  mintWSHubToken,
  wsAuthProtocols,
} from "@/features/console/api/console-queries";
import {
  SESSION_ENDED_CLOSE,
  consoleSessionEnded,
} from "@/features/console/lib/session-ended";
import { ApiClientError } from "@/lib/api-client";
import { queryClient } from "@/lib/query-client";
import type {
  WsConnectionState,
  WsIncomingMessage,
  WsOutgoingMessage,
} from "@/types/ws";

type ChannelListener = (payload: unknown) => void;

interface WebSocketState {
  status: WsConnectionState;
  socket: WebSocket | null;
  listeners: Map<string, Set<ChannelListener>>;
  // The channels the server confirmed ("subscribed") on the open socket and has
  // not refused or dropped since. Emptied when the socket closes.
  confirmed: ReadonlySet<string>;
  // When each channel's last frame came (Date.now()), on a store that tracks
  // liveness: every hook on a channel reads the same. Emptied when the socket closes.
  lastFrameAt: ReadonlyMap<string, number>;
  reconnectAttempts: number;
  reconnectTimer: ReturnType<typeof setTimeout> | null;
  pingTimer: ReturnType<typeof setInterval> | null;
  // Tracks the in-flight token mint so reconnect attempts that arrive
  // before the previous mint settles don't open a second WebSocket.
  pendingConnect: Promise<void> | null;
  // True once any WS session completed its welcome handshake. Deliberately
  // NOT reset by disconnect(): a later reconnect (or logout/login) still
  // means events may have been missed while no socket was live.
  everConnected: boolean;
}

interface WebSocketActions {
  connect: () => void;
  disconnect: () => void;
  subscribe: (channel: string, listener: ChannelListener) => void;
  unsubscribe: (channel: string, listener: ChannelListener) => void;
  send: (msg: WsOutgoingMessage) => void;
}

const MAX_RECONNECT_DELAY_MS = 30_000;
const PING_INTERVAL_MS = 25_000;

function getReconnectDelay(attempt: number): number {
  return Math.min(1000 * Math.pow(2, attempt), MAX_RECONNECT_DELAY_MS);
}

function buildWsUrl(path: string): string {
  const protocol = window.location.protocol === "https:" ? "wss:" : "ws:";
  const host = window.location.host;
  // No `?token=` — the JWT rides in `Sec-WebSocket-Protocol` instead.
  return `${protocol}//${host}${path}`;
}

interface SocketStoreOptions {
  /** Mints the socket's short-lived token. */
  mintToken: () => Promise<{ token: string }>;
  /** The socket's path: `/ws` (the staff hub) or `/ws/portal`. */
  path: string;
  /** Mint answers that are final: stop, spend nothing more. */
  finalStatuses: readonly number[];
  /**
   * Track each channel's last frame (lastFrameAt), and at each ping ask again for
   * the channels that have listeners but no confirmation: a lookup that failed, or
   * access given back since a refusal. The portal's socket does; the staff hub's,
   * whose refusals name no channel, does not.
   */
  trackLiveness?: boolean;
}

function without(set: ReadonlySet<string>, channel: string): Set<string> {
  const next = new Set(set);
  next.delete(channel);
  return next;
}

function withoutKey<V>(
  map: ReadonlyMap<string, V>,
  key: string,
): Map<string, V> {
  const next = new Map(map);
  next.delete(key);
  return next;
}

/**
 * A socket store: one connection, reconnecting with back-off, its listeners per
 * channel, and the channels the server confirmed. The staff hub (`/ws`) and the
 * portal's live socket (`/ws/portal`, stores/portal-socket-store.ts) are two
 * instances of it, so they cannot drift apart.
 */
export function createSocketStore(options: SocketStoreOptions) {
  return create<WebSocketState & WebSocketActions>()((set, get) => ({
    status: "disconnected",
    socket: null,
    listeners: new Map(),
    confirmed: new Set<string>(),
    lastFrameAt: new Map<string, number>(),
    reconnectAttempts: 0,
    reconnectTimer: null,
    pingTimer: null,
    pendingConnect: null,
    everConnected: false,

    connect: () => {
      const state = get();
      if (state.socket || state.pendingConnect) return;

      set({ status: "connecting" });

      // Mint a hub token, then open the WS with it as a subprotocol.
      // Anything between mint and open is racy with disconnect()/reconnect,
      // so we guard with `pendingConnect` (cleared only when THIS specific
      // promise settles, never when a later connect() has installed a
      // newer one) and re-check status before AND after creating the socket.
      // Declared before the async body so the closure can compare itself
      // against the store's current pendingConnect; nothing reads it until
      // after the first await, by which point the assignment has run.
      let pending: Promise<void> | null = null;
      pending = (async () => {
        let token: string;
        try {
          const minted = await options.mintToken();
          token = minted.token;
        } catch (err) {
          // A final answer (a 403: an account holding no permission has no
          // event socket; for the portal also a 404, the portal is off):
          // stop, spend nothing more.
          if (
            err instanceof ApiClientError &&
            options.finalStatuses.includes(err.status)
          ) {
            if (get().pendingConnect === pending)
              set({ status: "disconnected" });
            return;
          }
          // Mint failed (network, 401, etc.). Drop to reconnecting so the
          // backoff kicks in; if auth is broken the apiClient's refresh
          // path will surface the failure first. A superseded attempt
          // (newer pendingConnect installed) must not schedule anything.
          const s = get();
          if (s.status !== "disconnected" && s.pendingConnect === pending) {
            const attempts = s.reconnectAttempts;
            const delay = getReconnectDelay(attempts);
            set({ status: "reconnecting", reconnectAttempts: attempts + 1 });
            const timer = setTimeout(() => {
              set({ reconnectTimer: null });
              get().connect();
            }, delay);
            set({ reconnectTimer: timer });
          }
          return;
        }

        // The user may have called disconnect() while the mint was in
        // flight — or a newer connect() may have superseded this attempt
        // (disconnect()+connect() during a slow mint). Opening a socket in
        // either case would orphan a duplicate connection whose callbacks
        // then fight the live one's state.
        if (
          get().status === "disconnected" ||
          get().pendingConnect !== pending
        ) {
          return;
        }

        const ws = new WebSocket(
          buildWsUrl(options.path),
          wsAuthProtocols(token),
        );

        ws.onopen = () => {
          // disconnect() may have fired between `new WebSocket()` and the
          // open event, or the store may no longer own this socket. Close
          // and skip the bookkeeping.
          if (get().status === "disconnected" || get().socket !== ws) {
            ws.close();
            return;
          }
          // The back-off is reset by the server's welcome, not here: the server
          // can still refuse the socket after the upgrade (its sign-in or
          // permission check), and a reset at open would retry that every second.
          set({ status: "connected" });

          // Start application-level ping
          const pingTimer = setInterval(() => {
            const cur = get();
            if (cur.socket?.readyState === WebSocket.OPEN) {
              cur.send({ type: "ping" });
              if (options.trackLiveness) {
                const unconfirmed = Array.from(cur.listeners.keys()).filter(
                  (ch) => !cur.confirmed.has(ch),
                );
                if (unconfirmed.length > 0) {
                  cur.send({ type: "subscribe", channels: unconfirmed });
                }
              }
            }
          }, PING_INTERVAL_MS);
          set({ pingTimer });
        };

        ws.onmessage = (event: MessageEvent) => {
          // Ignore frames from a socket the store no longer owns — a stale
          // duplicate would otherwise double-fire every listener.
          if (get().socket !== ws) return;

          let msg: WsIncomingMessage;
          try {
            msg = JSON.parse(String(event.data)) as WsIncomingMessage;
          } catch {
            return;
          }

          if (msg.type === "welcome") {
            set({ reconnectAttempts: 0 });
            // Re-subscribe all channels on (re)connect
            const { listeners } = get();
            const channels = Array.from(listeners.keys());
            if (channels.length > 0) {
              get().send({ type: "subscribe", channels });
            }
            // Catch up after a reconnect: events published while we were
            // disconnected are gone for good (Redis pub/sub has no replay),
            // so refetch what's on screen. Ordered after the resubscribe so
            // nothing slips between the refetch and the live stream. First
            // connect skips this — queries are freshly fetched anyway.
            if (get().everConnected) {
              void queryClient.invalidateQueries({ refetchType: "active" });
            } else {
              set({ everConnected: true });
            }
            return;
          }

          if (msg.type === "subscribed" && msg.channel) {
            set({ confirmed: new Set(get().confirmed).add(msg.channel) });
            return;
          }

          // A refusal or a drop that names its channel (the portal socket's).
          if (msg.type === "error" && msg.channel) {
            set({ confirmed: without(get().confirmed, msg.channel) });
            return;
          }

          if (msg.type === "data" && msg.channel) {
            if (options.trackLiveness) {
              set({
                lastFrameAt: new Map(get().lastFrameAt).set(
                  msg.channel,
                  Date.now(),
                ),
              });
            }
            const { listeners } = get();
            const channelListeners = listeners.get(msg.channel);
            if (channelListeners) {
              for (const listener of channelListeners) {
                listener(msg.payload);
              }
            }
          }
        };

        ws.onclose = (event: CloseEvent) => {
          // Only the socket the store currently owns may run teardown — an
          // orphaned socket closing must not null the live connection's
          // state or schedule a competing reconnect loop.
          if (get().socket !== ws) return;

          // The server closed it because the sign-in that opened it has
          // ended (internal/ws/server.go, handleWS). Ask the app's session to
          // check itself: the refresh is refused and the app signs out. The
          // reconnect below still backs off, as a refused mint (401) does.
          if (event.code === SESSION_ENDED_CLOSE) {
            consoleSessionEnded();
          }

          const cur = get();
          if (cur.pingTimer) {
            clearInterval(cur.pingTimer);
          }
          set({
            socket: null,
            pingTimer: null,
            confirmed: new Set<string>(),
            lastFrameAt: new Map<string, number>(),
          });

          // Only reconnect if we weren't intentionally disconnecting
          if (cur.status !== "disconnected") {
            const attempts = cur.reconnectAttempts;
            const delay = getReconnectDelay(attempts);
            set({ status: "reconnecting", reconnectAttempts: attempts + 1 });
            const timer = setTimeout(() => {
              set({ reconnectTimer: null });
              get().connect();
            }, delay);
            set({ reconnectTimer: timer });
          }
        };

        ws.onerror = () => {
          // onclose will fire after onerror, so reconnect is handled there
        };

        // disconnect() between `new WebSocket()` and here would have only
        // seen socket: null; the freshly-created `ws` would orphan with no
        // close path. Re-check and clean up if anything flipped underneath.
        if (
          get().status === "disconnected" ||
          get().pendingConnect !== pending
        ) {
          ws.close();
          return;
        }
        set({ socket: ws });
      })().finally(() => {
        // Only clear if THIS specific pending is still the in-flight one.
        // disconnect() + connect() may have installed a newer pending while
        // the previous mint was still resolving; clobbering it would let a
        // third concurrent connect() slip through the guard.
        if (get().pendingConnect === pending) {
          set({ pendingConnect: null });
        }
      });

      set({ pendingConnect: pending });
    },

    disconnect: () => {
      const state = get();
      // Set status first so onclose doesn't trigger reconnect
      set({ status: "disconnected" });

      if (state.pingTimer) {
        clearInterval(state.pingTimer);
      }
      if (state.reconnectTimer) {
        clearTimeout(state.reconnectTimer);
      }
      if (state.socket) {
        state.socket.close();
      }
      set({
        socket: null,
        pingTimer: null,
        reconnectTimer: null,
        reconnectAttempts: 0,
        confirmed: new Set<string>(),
        lastFrameAt: new Map<string, number>(),
        // Clear the in-flight mint marker so a subsequent connect() isn't
        // blocked. The mint promise itself can still settle in the
        // background — its inner code re-checks `status === "disconnected"`
        // before opening the socket, so it'll bail out harmlessly.
        pendingConnect: null,
      });
    },

    subscribe: (channel: string, listener: ChannelListener) => {
      const { listeners, socket } = get();
      const existing = listeners.get(channel);
      const isNewChannel = !existing || existing.size === 0;

      const updated = new Map(listeners);
      const channelSet = new Set(existing);
      channelSet.add(listener);
      updated.set(channel, channelSet);
      set({ listeners: updated });

      // Send subscribe message if this is a new channel
      if (isNewChannel && socket?.readyState === WebSocket.OPEN) {
        get().send({ type: "subscribe", channels: [channel] });
      }
    },

    unsubscribe: (channel: string, listener: ChannelListener) => {
      const { listeners, socket } = get();
      const existing = listeners.get(channel);
      if (!existing) return;

      const channelSet = new Set(existing);
      channelSet.delete(listener);

      const updated = new Map(listeners);
      if (channelSet.size === 0) {
        updated.delete(channel);
        // Unsubscribe from server when no listeners remain
        if (socket?.readyState === WebSocket.OPEN) {
          get().send({ type: "unsubscribe", channels: [channel] });
        }
        set({
          confirmed: without(get().confirmed, channel),
          lastFrameAt: withoutKey(get().lastFrameAt, channel),
        });
      } else {
        updated.set(channel, channelSet);
      }
      set({ listeners: updated });
    },

    send: (msg: WsOutgoingMessage) => {
      const { socket } = get();
      if (socket?.readyState === WebSocket.OPEN) {
        socket.send(JSON.stringify(msg));
      }
    },
  }));
}

/** The staff event hub, /ws. */
export const useWebSocketStore = createSocketStore({
  // Read at call time, so a test's spy on the module export is the one called.
  mintToken: () => mintWSHubToken(),
  path: "/ws",
  finalStatuses: [403],
});
