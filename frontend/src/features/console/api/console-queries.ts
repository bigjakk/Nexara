import { useQuery, useMutation, useQueryClient } from "@tanstack/react-query";
import { apiClient } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";

export type ConsoleScopeType =
  "node_shell" | "vm_serial" | "vm_vnc" | "ct_attach" | "ct_vnc" | "pbs_shell";

export interface MintConsoleTokenParams {
  /** Empty for pbs_shell. */
  clusterId: string;
  /** The PBS server a pbs_shell is for; its token comes from the server's own route. */
  pbsServerId?: string;
  node: string;
  type: ConsoleScopeType;
  /** Required for everything except node_shell. */
  vmid?: number;
  /**
   * When true, the backend skips the audit-log entry for this mint and only
   * slog's it. Used by background previews (VM thumbnails) so they don't
   * flood the activity feed on every page visit. Honoured only for
   * vm_vnc / ct_vnc — user-initiated console types always audit.
   */
  silent?: boolean;
}

export interface ConsoleTokenResponse {
  token: string;
  expires_in: number;
}

/**
 * Mint a short-lived (60 second), scope-locked JWT for a single console
 * WebSocket upgrade. Call this immediately before opening /ws/console or
 * /ws/vnc — those endpoints reject regular access tokens (security review
 * fix #1: per-cluster RBAC enforcement).
 *
 * The backend POST /api/v1/auth/console-token enforces the per-cluster
 * RBAC check before issuing the token. The token is bound to the exact
 * (cluster, node, vmid, type) tuple supplied here; passing it to a
 * different upgrade is rejected.
 */
export async function mintConsoleToken(
  params: MintConsoleTokenParams,
): Promise<ConsoleTokenResponse> {
  if (params.type === "pbs_shell") {
    return apiClient.post<ConsoleTokenResponse>(
      apiPath`/api/v1/pbs-servers/${params.pbsServerId ?? ""}/console-token`,
      {},
    );
  }
  const body: {
    cluster_id: string;
    node: string;
    type: ConsoleScopeType;
    vmid?: number;
    silent?: boolean;
  } = {
    cluster_id: params.clusterId,
    node: params.node,
    type: params.type,
  };
  if (params.vmid !== undefined) {
    body.vmid = params.vmid;
  }
  if (params.silent === true) {
    body.silent = true;
  }
  return apiClient.post<ConsoleTokenResponse>(
    apiPath`/api/v1/auth/console-token`,
    body,
  );
}

/**
 * How early a cached console token is retired before its real expiry.
 * Covers the cache-hit -> WS upgrade round-trip so a reused token can't
 * lapse in the gap between us handing it over and the server validating it.
 */
const CONSOLE_TOKEN_REUSE_MARGIN_MS = 5_000;

export type ConsoleTokenMinter = (
  params: MintConsoleTokenParams,
) => Promise<string>;

/**
 * Build a per-console-session minter that reuses a still-valid token for the
 * same scope instead of minting a fresh one.
 *
 * Every non-silent mint writes an audit row, and the auto-reconnect backoff
 * (1s/2s/4s/8s/10s — see MAX_CONSOLE_AUTO_RETRIES) fits comfortably inside
 * the token's 60s TTL. Without reuse, one dropped connection emitted six
 * identical `console_token_mint` entries; restoring a handful of persisted
 * tabs on login turned that into a flood in the activity feed.
 *
 * Replay within the TTL is safe: console tokens carry no jti and the WS
 * middleware validates signature + expiry + exact scope match only — there
 * is no single-use enforcement to defeat (internal/ws/server.go).
 *
 * The cache is keyed on the whole scope tuple, so a tab whose guest migrated
 * to another node re-mints — its old token is locked to the old node and
 * would be rejected at upgrade.
 */
export function createConsoleTokenMinter(): ConsoleTokenMinter {
  let cached: { key: string; token: string; expiresAt: number } | null = null;

  return async (params) => {
    const key = [
      params.clusterId,
      params.pbsServerId ?? "",
      params.node,
      params.type,
      params.vmid ?? "",
      params.silent === true ? "1" : "0",
    ].join("|");

    const now = Date.now();
    if (cached !== null && cached.key === key && now < cached.expiresAt) {
      return cached.token;
    }

    const minted = await mintConsoleToken(params);
    cached = {
      key,
      token: minted.token,
      expiresAt:
        now +
        Math.max(0, minted.expires_in * 1000 - CONSOLE_TOKEN_REUSE_MARGIN_MS),
    };
    return minted.token;
  };
}

/**
 * Mint a short-lived (60 second) JWT for the generic /ws hub upgrade.
 *
 * Per remediation 2.7, the long-lived access token is no longer accepted
 * on any WebSocket upgrade — every WS connection mints a single-purpose
 * scoped JWT first. The hub token is the equivalent of mintConsoleToken
 * for non-console subscriptions (cluster metrics, alerts, events, etc.).
 *
 * The token is delivered to the server via
 * `Sec-WebSocket-Protocol: nexara.token, nexara.token.<jwt>` so it never
 * appears in the URL — keeping it out of proxy access logs, browser
 * history, and Referer headers.
 */
export async function mintWSHubToken(): Promise<ConsoleTokenResponse> {
  return apiClient.post<ConsoleTokenResponse>(apiPath`/api/v1/auth/ws-token`);
}

/**
 * Build the `protocols` argument for `new WebSocket(url, protocols)` from
 * a scoped JWT. The first entry is the static negotiation marker the
 * server echoes back; the second carries the JWT. Both halves must be
 * sent — the browser fails the connection (code 1006) if the server
 * doesn't acknowledge one of the requested subprotocols.
 *
 * Exposed as a helper so all four console components and the hub store
 * use the same protocol shape — drift here would silently break auth.
 */
export function wsAuthProtocols(token: string): [string, string] {
  return ["nexara.token", "nexara.token." + token];
}

/**
 * Build the /ws/vnc upgrade URL. The token rides in Sec-WebSocket-Protocol
 * (see wsAuthProtocols) — the URL only carries the scope-validation params
 * the backend matches against the JWT's ConsoleScope.
 *
 * Shared by every VNC surface (floating console, detail-page preview) so
 * the scope params can't drift between them.
 */
export function buildVncWsUrl(
  clusterID: string,
  node: string,
  vmid?: number,
  guestType?: string,
): string {
  const protocol = window.location.protocol === "https:" ? "wss:" : "ws:";
  const host = window.location.host;
  const params = new URLSearchParams({
    cluster_id: clusterID,
    node,
  });
  if (vmid !== undefined) {
    params.set("vmid", String(vmid));
  }
  if (guestType) {
    params.set("type", guestType);
  }
  return `${protocol}//${host}/ws/vnc?${params.toString()}`;
}

export interface ISOImage {
  volid: string;
  storage: string;
  name: string;
  size: number;
  ctime: number;
}

export function useNodeISOs(
  clusterId: string,
  nodeName: string,
  enabled: boolean,
) {
  return useQuery({
    queryKey: ["clusters", clusterId, "nodes", nodeName, "isos"],
    queryFn: () =>
      apiClient.list<ISOImage>(
        apiPath`/api/v1/clusters/${clusterId}/nodes/${nodeName}/isos`,
      ),
    enabled: enabled && clusterId.length > 0 && nodeName.length > 0,
    staleTime: 30_000,
  });
}

interface MountISOParams {
  clusterId: string;
  vmId: string;
  volid: string; // "local:iso/file.iso" or "none" to eject
  device?: string | undefined; // the CD/DVD drive key; omitted when there is one
}

export function useMountISO() {
  const queryClient = useQueryClient();

  return useMutation({
    mutationFn: ({ clusterId, vmId, volid, device }: MountISOParams) =>
      apiClient.post<{ status: string; device: string }>(
        apiPath`/api/v1/clusters/${clusterId}/vms/${vmId}/media`,
        device ? { volid, device } : { volid },
      ),
    onSuccess: (_data, variables) => {
      void queryClient.invalidateQueries({
        queryKey: [
          "clusters",
          variables.clusterId,
          "vms",
          variables.vmId,
          "config",
        ],
      });
    },
  });
}
