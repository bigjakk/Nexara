/** The nearest ancestor that scrolls (overflow-y auto or scroll), or null. */
export function nearestScrollBox(el: Element): HTMLElement | null {
  for (let p = el.parentElement; p !== null; p = p.parentElement) {
    const { overflowY } = getComputedStyle(p);
    if (overflowY === "auto" || overflowY === "scroll") return p;
  }
  return null;
}

/**
 * Scrolls only `el`'s nearest scroll box, so `el`'s top sits `gap` px below the
 * box's top. Element.scrollIntoView scrolls every ancestor that can scroll,
 * the app shell's overflow-hidden column included (it can, once the Activity
 * panel overflows it): the column then sits shifted, its top bar gone and a
 * gap under the page, and nothing lets the user scroll it back.
 */
export function scrollToTopWithin(el: Element, gap = 0): void {
  const box = nearestScrollBox(el);
  if (box === null) return;
  box.scrollTop +=
    el.getBoundingClientRect().top - box.getBoundingClientRect().top - gap;
}
