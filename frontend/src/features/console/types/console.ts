export type ConsoleType =
  | "node_shell"
  | "vm_serial"
  | "ct_attach"
  | "vm_vnc"
  | "ct_vnc"
  /** The PBS host's shell: a login prompt, opened through the server's own route. */
  | "pbs_shell";

/**
 * Auto-reconnect budget for transient console drops. Live migrations need
 * the longest window: the guest keeps running but its node changes, and
 * resolveAndReconnect only finds the new node once the collector has synced
 * it. Stopped guests don't burn retries — they park as "guest-stopped".
 */
export const MAX_CONSOLE_AUTO_RETRIES = 5;

export type ConsoleStatus =
  /**
   * Restored or background tab that has never been the active tab — no
   * connection has been dialled for it yet. Tabs connect lazily on first
   * activation so a login doesn't reopen every persisted session at once
   * (each one mints an audited token and holds a Proxmox console slot).
   */
  | "idle"
  | "connecting"
  | "connected"
  | "disconnected"
  | "reconnecting"
  | "error"
  /** Guest is powered off — parked until it powers back on (no auto-retries). */
  | "guest-stopped";

export type ConsoleResourceKind = "vm" | "ct";

export interface ConsoleTab {
  id: string;
  /** Empty for a PBS shell, which belongs to a server, not a cluster. */
  clusterID: string;
  node: string;
  vmid?: number;
  /** The PBS server a pbs_shell opens. */
  pbsServerId?: string;
  type: ConsoleType;
  label: string;
  status: ConsoleStatus;
  reconnectKey: number;
  /** DB UUID of the VM/CT resource (for lifecycle actions). */
  resourceId?: string;
  /** Whether this is a VM or container. */
  kind?: ConsoleResourceKind;
}

/** What a console connects to: a tab before it has an id or a connection. */
export type ConsoleTarget = Omit<ConsoleTab, "id" | "status" | "reconnectKey">;
