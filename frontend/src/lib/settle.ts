export type Outcome<T> =
  { kind: "same" } | { kind: "set"; value: T } | { kind: "clear" };

/**
 * One key: what the dialog opened with (null for unset) against what it holds
 * now. Unset against unset is no change; a value turned unset is a clear; a
 * value that is not what was there is a set. A draft of `undefined` is a key
 * the dialog does not edit.
 */
export function settle<T extends number | string>(
  was: T | null,
  draft: T | null | undefined,
): Outcome<T> {
  if (draft === undefined) return { kind: "same" };
  if (draft === null)
    return was === null ? { kind: "same" } : { kind: "clear" };
  return draft === was ? { kind: "same" } : { kind: "set", value: draft };
}
