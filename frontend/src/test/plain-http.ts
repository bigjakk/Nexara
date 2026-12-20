import { vi } from "vitest";

/**
 * The page as a plain-HTTP install serves it: no secure context and no
 * navigator.clipboard (call it after userEvent.setup(), which installs a stub),
 * and a document.execCommand("copy") that records the value of the textarea
 * selected last, as the browser would copy it. restore() undoes all of it.
 */
export function servePlainHttp(): {
  copied: string[];
  copiedFrom: Element[];
  restore: () => void;
} {
  const undo: (() => void)[] = [];
  // value undefined removes the property, as a browser leaves it out.
  const replace = (target: object, key: string, value?: unknown) => {
    const before = Object.getOwnPropertyDescriptor(target, key);
    if (value === undefined) Reflect.deleteProperty(target, key);
    else Object.defineProperty(target, key, { value, configurable: true });
    undo.push(() => {
      if (before) Object.defineProperty(target, key, before);
      else Reflect.deleteProperty(target, key);
    });
  };
  const selected: HTMLTextAreaElement[] = [];
  const spy = vi
    .spyOn(HTMLTextAreaElement.prototype, "select")
    .mockImplementation(function (this: HTMLTextAreaElement) {
      selected.push(this);
    });
  undo.push(() => {
    spy.mockRestore();
  });
  const copied: string[] = [];
  const copiedFrom: Element[] = [];
  replace(window, "isSecureContext", false);
  replace(navigator, "clipboard");
  replace(document, "execCommand", (command: string) => {
    const field = selected.at(-1);
    if (command !== "copy" || field === undefined) return false;
    copied.push(field.value);
    copiedFrom.push(field);
    return true;
  });
  return {
    copied,
    copiedFrom,
    restore: () => {
      for (const step of undo.reverse()) step();
    },
  };
}
