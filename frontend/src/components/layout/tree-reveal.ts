import { createContext } from "react";

/**
 * Navigation state for a link followed inside the tree panel (a guest's row, a
 * favourite): what it opens is in sight already, so the panel is not scrolled.
 */
export const FROM_TREE = { fromTree: true };

export function isFromTree(state: unknown): boolean {
  return (
    typeof state === "object" &&
    state !== null &&
    "fromTree" in state &&
    state.fromTree === true
  );
}

/**
 * Told by the open guest's row that it is on the page, during `navigation`
 * (a location key). TreeView brings the row into sight when that navigation
 * came from outside the panel. Null outside a TreeView.
 */
export const RevealGuestRow = createContext<
  ((row: HTMLElement, navigation: string) => void) | null
>(null);
