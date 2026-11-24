import { useState } from "react";

/** How many rows a list from useShowMore shows until it is opened. */
export const SHOW_MORE_FIRST = 10;

export interface ShowMoreList {
  /** Whether the list is long enough to fold, and so has a toggle. */
  foldable: boolean;
  expanded: boolean;
  /** How many rows are held back now: 0 once it is opened. */
  hidden: number;
  /**
   * Whether to render the row at this index `hidden`. Folded rows are hidden,
   * not dropped: a row that a newer one pushes under the fold keeps its own
   * state, such as the restore dialog open on it.
   */
  isHidden: (index: number) => boolean;
  setExpanded: (expanded: boolean) => void;
}

/**
 * A long list shown by its first rows, with the rest behind "Show N more": a
 * guest's backups newest first, where the newest few say whether it is backed
 * up and the rest are a click away for a restore from a given day. Folding
 * away one row saves nothing, as the toggle takes its place, so a list one row
 * over the limit is shown whole.
 */
export function useShowMore(count: number): ShowMoreList {
  const [expanded, setExpanded] = useState(false);
  const foldable = count > SHOW_MORE_FIRST + 1;
  const folded = foldable && !expanded;
  return {
    foldable,
    expanded,
    hidden: folded ? count - SHOW_MORE_FIRST : 0,
    isHidden: (index) => folded && index >= SHOW_MORE_FIRST,
    setExpanded,
  };
}
