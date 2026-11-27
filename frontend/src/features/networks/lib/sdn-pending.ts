/** An SDN object as the pending view lists it (pve-network SDN.pm
 *  pending_config): the applied values, each change not yet applied under
 *  `pending` ("deleted" for a removed key), and the object's state. */
export interface SDNPendingRow {
  pending?: Record<string, unknown>;
  state?: string;
}

/**
 * The object as it will be once applied, which is what Proxmox's grids show
 * (Utils.js render_sdn_pending): each staged value over the applied one, a key
 * staged as "deleted" left out. A deleted object keeps its applied values, which
 * its row strikes through. `renames` maps a key as Proxmox spells it to the
 * row's own name for it (a VNet's isolate-ports is isolate).
 */
export function sdnStaged<T extends SDNPendingRow>(
  row: T,
  renames: Record<string, string> = {},
): T {
  if (row.pending === undefined || row.state === "deleted") return row;
  const staged = { ...row };
  // The row's own keys, by name: what Proxmox staged replaces them.
  const out = staged as unknown as Record<string, unknown>;
  for (const [key, value] of Object.entries(row.pending)) {
    const name = renames[key] ?? key;
    if (value === "deleted") {
      // eslint-disable-next-line @typescript-eslint/no-dynamic-delete -- a key Proxmox stages as removed
      delete out[name];
    } else {
      out[name] = value;
    }
  }
  return staged;
}

/** The changes behind a row's state, "key: value" each, as the tooltip of
 *  Proxmox's state column lists them (Utils.js render_sdn_pending_state). */
export function sdnPendingChanges(row: SDNPendingRow): string[] {
  const applied = row as Record<string, unknown>;
  return Object.entries(row.pending ?? {})
    .filter(
      ([key, value]) => JSON.stringify(applied[key]) !== JSON.stringify(value),
    )
    .map(
      ([key, value]) =>
        `${key}: ${typeof value === "string" ? value : JSON.stringify(value)}`,
    );
}
