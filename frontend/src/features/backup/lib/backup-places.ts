/**
 * Where a set of backup listings lives, in one phrase: a shared storage by its
 * name, a local one by its name and the nodes it was read on.
 * "local (pve-01, pve-02), store01".
 */
export function storagePlaces(
  listings: readonly { storage: string; node: string }[],
): string {
  const nodes = new Map<string, string[]>();
  for (const l of listings) {
    const list = nodes.get(l.storage) ?? [];
    if (l.node !== "" && !list.includes(l.node)) list.push(l.node);
    nodes.set(l.storage, list);
  }
  return [...nodes.entries()]
    .sort(([a], [b]) => a.localeCompare(b))
    .map(([storage, on]) =>
      on.length === 0 ? storage : `${storage} (${on.sort().join(", ")})`,
    )
    .join(", ");
}

/** One archive's storage inside a sentence: "store01", or "local on pve-02". */
export function archivePlace(a: { storage: string; node: string }): string {
  return a.node === "" ? a.storage : `${a.storage} on ${a.node}`;
}
