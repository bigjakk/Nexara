import { act } from "@testing-library/react";
import { vi } from "vitest";

/**
 * jsdom runs no animations, so Radix's Presence unmounts a closing dialog at
 * once. This reports one from data-state, as tw-animate-css gives a browser, so
 * a closing part stays mounted until endAnimation ends it. Returns the restore.
 */
export function animateByDataState(): () => void {
  const realGetComputedStyle = window.getComputedStyle.bind(window);
  const spy = vi
    .spyOn(window, "getComputedStyle")
    .mockImplementation((element: Element, pseudo?: string | null) => {
      const style = realGetComputedStyle(element, pseudo);
      return new Proxy(style, {
        get(target, prop) {
          if (prop === "animationName") {
            const state = element.getAttribute("data-state");
            if (state === "open") return "enter";
            if (state === "closed") return "exit";
            return "none";
          }
          const value: unknown = Reflect.get(target, prop);
          return typeof value === "function"
            ? (value as (...args: unknown[]) => unknown).bind(target)
            : value;
        },
      });
    });
  // Presence names the animation that ended through CSS.escape, which jsdom lacks.
  const scope = globalThis as { CSS?: unknown };
  const hadCSS = scope.CSS !== undefined;
  if (!hadCSS) scope.CSS = { escape: (name: string) => name };
  return () => {
    spy.mockRestore();
    if (!hadCSS) delete scope.CSS;
  };
}

/** Ends the animation an element is running, as a browser's animationend does. */
export function endAnimation(element: Element): void {
  // jsdom has no AnimationEvent; Presence reads only its animationName.
  const event = new Event("animationend", { bubbles: true });
  Object.defineProperty(event, "animationName", {
    value: window.getComputedStyle(element).animationName,
  });
  act(() => {
    element.dispatchEvent(event);
  });
}
