/**
 * A VM's queued configuration changes. A change Proxmox cannot make on the
 * running VM (one hot-plug does not cover) waits in the config's pending
 * section until the VM next starts. GET …/pending lists every key with its
 * value now (`value`), the value queued (`pending`) and a queued removal
 * (`delete` 1, or 2 when forced), as config_with_pending_array builds it
 * (pve-guest-common src/PVE/GuestHelpers.pm). Proxmox's own grid
 * (PendingObjectGrid, proxmox-widget-toolkit) counts a key as changed when its
 * pending value is not empty or its removal is queued, and its Revert sends
 * the row's keys as `revert` (pve-manager www/manager6/button/Revert.js).
 */
export interface PendingConfigRow {
  key: string;
  value?: string;
  pending?: string;
  delete?: number;
}

/** One key's queued change. */
export interface PendingChange {
  key: string;
  /** The value now; undefined for a key the VM only gets at its next start. */
  current: string | undefined;
  /** The value at the next start; undefined for a removal. */
  next: string | undefined;
  /** The key goes at the next start. */
  removal: boolean;
}

/** The keys with a queued change, by key. */
export function pendingChanges(
  rows: readonly PendingConfigRow[] | undefined,
): Map<string, PendingChange> {
  const changes = new Map<string, PendingChange>();
  for (const row of rows ?? []) {
    const removal = (row.delete ?? 0) > 0;
    const next = removal || row.pending === "" ? undefined : row.pending;
    if (!removal && next === undefined) continue;
    changes.set(row.key, { key: row.key, current: row.value, next, removal });
  }
  return changes;
}

/** The changes among `keys`, in their order. */
export function changesAmong(
  changes: ReadonlyMap<string, PendingChange>,
  keys: readonly string[],
): PendingChange[] {
  return keys.flatMap((key) => {
    const change = changes.get(key);
    return change ? [change] : [];
  });
}

/** The config write that reverts `changes`: their keys alone, as Revert sends them. */
export function revertFields(
  changes: readonly PendingChange[],
): Record<string, string> {
  return { revert: changes.map((c) => c.key).join(",") };
}

/**
 * A container's Revert: the keys it drops and the digest of the file they were
 * read from (none when the read had none), and nothing else.
 */
export function containerRevertFields(
  keys: readonly string[],
  digest: string,
): Record<string, string> {
  return digest === ""
    ? { revert: keys.join(",") }
    : { revert: keys.join(","), digest };
}
