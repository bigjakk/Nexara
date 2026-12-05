/**
 * Proxmox's apt history (pve-manager 9.2.31, and PBS's own): one transaction of
 * the apt log, under Proxmox's hyphenated names.
 */
export interface AptHistoryPackage {
  /** install, reinstall, upgrade, downgrade, remove, purge or disappear. */
  action: string;
  arch?: string;
  automatic?: boolean;
  "new-version"?: string;
  "old-version"?: string;
  package: string;
}

export interface AptHistoryEntry {
  "command-line"?: string;
  comment?: string;
  /** Missing while the transaction runs and when it was interrupted. */
  "end-time"?: number;
  error?: string;
  packages: AptHistoryPackage[] | null;
  "requested-by"?: string;
  "requested-by-uid"?: number;
  /** Tells a transaction without an end time that still runs from one that was interrupted; missing when that could not be checked. */
  running?: boolean;
  /** With start-time, names the transaction. */
  "start-index": number;
  "start-time": number;
}
