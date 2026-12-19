import { useCallback, useRef } from "react";

/**
 * Keeps a modal's overlay under its content: the Dialog, AlertDialog and Sheet
 * in ui/ use it.
 *
 * Radix portals the overlay and the content into <body> as two siblings at the
 * same z-index, so the later one is on top, and keeps each mounted until its
 * own exit animation ends: the overlay's (150 ms) before the content's (200 ms,
 * a Sheet's 300 ms). A dialog opened again in that gap mounts a new overlay at
 * the end of <body>, after the content still there, which opened again under
 * it: greyed out, every click caught by the overlay, until Escape closed it.
 * So an overlay that mounts after its content goes back before it in <body>.
 *
 * `contentRef` is the content's own ref; use the `content` returned instead.
 */
export function useOverlayUnderContent<T extends HTMLElement>(
  contentRef: (node: T | null) => (() => void) | undefined,
) {
  const overlayNode = useRef<HTMLElement | null>(null);
  const contentNode = useRef<T | null>(null);

  const overlay = useCallback((node: HTMLElement | null) => {
    overlayNode.current = node;
    putUnder(node, contentNode.current);
  }, []);

  const content = useCallback(
    (node: T | null) => {
      // A content mounted again is appended after its overlay: already right.
      contentNode.current = node;
      const cleanup = contentRef(node);
      if (cleanup === undefined) return undefined;
      // With a cleanup to run, React does not call this ref again with null.
      return () => {
        contentNode.current = null;
        cleanup();
      };
    },
    [contentRef],
  );

  return { overlay, content };
}

// Moves the overlay, which holds nothing focusable, never the content, which
// may hold focus. Each is the only node of its own portal, so React, which
// removes them by node, does not mind where in <body> they are.
function putUnder(overlay: HTMLElement | null, content: HTMLElement | null) {
  if (overlay === null || content === null) return;
  if (overlay.parentNode !== content.parentNode) return;
  if (
    content.compareDocumentPosition(overlay) & Node.DOCUMENT_POSITION_FOLLOWING
  ) {
    content.before(overlay);
  }
}
