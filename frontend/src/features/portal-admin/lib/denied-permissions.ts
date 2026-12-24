import {
  isImpliedBy,
  PERMISSION_GROUPS,
  withImplied,
} from "@/features/portal/lib/permissions";

const EVERY: readonly string[] = PERMISSION_GROUPS.flatMap(
  (g) => g.permissions,
);

const inOrder = (set: ReadonlySet<string>) => EVERY.filter((p) => set.has(p));

/** The permissions left when `denied` is off. */
export function allowedOf(denied: readonly string[]): string[] {
  return EVERY.filter((p) => !denied.includes(p));
}

/**
 * `denied` with these permissions turned on or off, as the server closes it: a
 * read that is off takes what needs it along, and turning one of those on
 * brings its read back.
 */
export function setAllowed(
  denied: readonly string[],
  permissions: readonly string[],
  on: boolean,
): string[] {
  if (on) {
    const back = withImplied(permissions);
    return denied.filter((p) => !back.includes(p));
  }
  const off = new Set([...denied, ...permissions]);
  for (const p of EVERY) {
    if (permissions.some((read) => isImpliedBy(read, [p]))) off.add(p);
  }
  return inOrder(off);
}

export function sameDenied(a: readonly string[], b: readonly string[]) {
  return a.length === b.length && a.every((p) => b.includes(p));
}
