/**
 * The page as a plain-HTTP install serves it: no secure context and no
 * navigator.clipboard (call it after userEvent.setup(), which installs a stub),
 * and a document.execCommand("copy") that records the selection in the focused
 * field, or in the field copyText appended to <body> when it was given none.
 * Inside a dialog assert copiedFrom too: a field outside a focus trap would lose
 * the focus the copy needs, which this does not model. restore() undoes it all.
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
  const withSelection = (el: Element | null) =>
    (el instanceof HTMLTextAreaElement || el instanceof HTMLInputElement) &&
    (el.selectionEnd ?? 0) > (el.selectionStart ?? 0)
      ? el
      : undefined;
  const copied: string[] = [];
  const copiedFrom: Element[] = [];
  replace(window, "isSecureContext", false);
  replace(navigator, "clipboard");
  replace(document, "execCommand", (command: string) => {
    const field =
      withSelection(document.activeElement) ??
      withSelection(document.body.lastElementChild);
    if (command !== "copy" || field === undefined) return false;
    copied.push(
      field.value.slice(field.selectionStart ?? 0, field.selectionEnd ?? 0),
    );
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
