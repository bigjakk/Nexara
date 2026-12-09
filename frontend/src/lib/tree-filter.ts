/** One row of a tree, as the filter box sees it. */
export interface TreeFilterNode {
  /** Unique within the tree it is filtered with. */
  id: string;
  /** What the row shows. Each word is matched in it, without regard to case. */
  label: string;
  children?: readonly TreeFilterNode[];
}

export interface TreeFilterResult {
  /** Rows to keep: a match, everything above one, and everything under one. */
  visible: ReadonlySet<string>;
  /**
   * Branches to hold open so a match under them can be seen. Held, not
   * stored: the tree's own expansion is left alone, and is what shows again
   * once the box is cleared.
   */
  open: ReadonlySet<string>;
}

/** What the box holds, as the rows are compared with it. */
export function normalizeTreeFilter(raw: string): string {
  return raw.trim().toLowerCase();
}

/**
 * Narrows a tree to the rows whose label holds every word of `query` (already
 * normalised), each on its own, as the lists' search matches words: "101
 * linux" finds "101 linux01". Null for a blank query: nothing is filtered, and
 * callers skip the lookups.
 */
export function filterTree(
  roots: readonly TreeFilterNode[],
  query: string,
): TreeFilterResult | null {
  if (query === "") return null;
  const visible = new Set<string>();
  const open = new Set<string>();
  const words = query.split(/\s+/).filter((word) => word !== "");

  /** Whether `node` or anything under it matches by itself. */
  function visit(node: TreeFilterNode, underMatch: boolean): boolean {
    const label = node.label.toLowerCase();
    const matches = words.every((word) => label.includes(word));
    let matchBelow = false;
    for (const child of node.children ?? []) {
      if (visit(child, underMatch || matches)) matchBelow = true;
    }
    if (matchBelow) open.add(node.id);
    if (underMatch || matches || matchBelow) visible.add(node.id);
    return matches || matchBelow;
  }

  for (const root of roots) visit(root, false);
  return { visible, open };
}
