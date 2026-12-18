import { useEffect, useRef } from "react";

/**
 * Puts `suggestion` into a dialog's empty field once per opening, as soon as it
 * is known. From then on the field is the user's: emptied, it stays empty, and
 * a value typed before the suggestion came is kept. Filling it whenever it was
 * empty put the default back the moment it was deleted, ahead of what was typed.
 */
export function usePrefillOnOpen(
  open: boolean,
  suggestion: string | undefined,
  value: string,
  setValue: (value: string) => void,
): void {
  // Whether this opening is done with the field: filled, or typed in first.
  const settled = useRef(false);
  useEffect(() => {
    if (!open) {
      settled.current = false;
      return;
    }
    if (settled.current) return;
    if (value !== "") {
      settled.current = true;
      return;
    }
    if (suggestion === undefined) return;
    settled.current = true;
    setValue(suggestion);
  }, [open, suggestion, value, setValue]);
}
