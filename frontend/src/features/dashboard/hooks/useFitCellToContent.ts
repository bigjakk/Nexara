import { createContext, use, useCallback } from "react";

/**
 * Set by the dashboard grid around each widget: hands the grid the height in
 * px that the widget's content needs, and the grid sizes the cell to it.
 */
export const CellHeightContext = createContext<((px: number) => void) | null>(
  null,
);

/**
 * A ref for the element that holds all of a widget's content at its natural
 * height. The dashboard grid then sizes the widget's cell to the fewest rows
 * that hold it, so the widget does not scroll inside, and its height can no
 * longer be dragged. Nothing around the element may add height: the widget's
 * root takes no border or vertical padding. Does nothing outside the grid.
 */
export function useFitCellToContent(): (
  element: HTMLElement | null,
) => (() => void) | undefined {
  const report = use(CellHeightContext);
  return useCallback(
    (element: HTMLElement | null) => {
      if (element === null || report === null) return undefined;
      const observer = new ResizeObserver(() => {
        report(Math.ceil(element.getBoundingClientRect().height));
      });
      observer.observe(element);
      return () => {
        observer.disconnect();
      };
    },
    [report],
  );
}
