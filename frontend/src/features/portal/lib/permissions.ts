import type { TFunction } from "i18next";

/** The portal's checkbox permissions, in the groups the dialog shows. */
export const PERMISSION_GROUPS = [
  {
    group: "control",
    permissions: [
      "control.console",
      "control.start",
      "control.stop",
      "control.restart",
    ],
  },
  {
    group: "snapshots",
    permissions: [
      "snapshot.read",
      "snapshot.create",
      "snapshot.rollback",
      "snapshot.delete",
    ],
  },
  {
    group: "backups",
    permissions: [
      "backup.read",
      "backup.create",
      "backup.restore",
      "backup.delete",
    ],
  },
  { group: "settings", permissions: ["settings.password"] },
  {
    group: "users",
    permissions: ["user.read", "user.create", "user.update", "user.delete"],
  },
  { group: "activity", permissions: ["activity.read"] },
] as const;

/** What each of these asks to see first (the server stores the closure). */
const IMPLIED: Record<string, string> = {
  "snapshot.create": "snapshot.read",
  "snapshot.rollback": "snapshot.read",
  "snapshot.delete": "snapshot.read",
  "backup.create": "backup.read",
  "backup.restore": "backup.read",
  "backup.delete": "backup.read",
  "user.create": "user.read",
  "user.update": "user.read",
  "user.delete": "user.read",
};

/** `chosen` plus everything it implies. */
export function withImplied(chosen: readonly string[]): string[] {
  const out = new Set(chosen);
  for (const p of chosen) {
    const implied = IMPLIED[p];
    if (implied !== undefined) out.add(implied);
  }
  return [...out];
}

/** A box ticked only because another one implies it: ticked and locked. */
export function isImpliedBy(
  permission: string,
  chosen: readonly string[],
): boolean {
  return chosen.some((p) => IMPLIED[p] === permission);
}

const CHECKBOXES: readonly string[] = PERMISSION_GROUPS.flatMap(
  (g) => g.permissions,
);

/** Nothing is off: an owner on a machine whose provider limits nothing. */
export function holdsEverything(permissions: readonly string[]): boolean {
  return CHECKBOXES.every((p) => permissions.includes(p));
}

/**
 * A person's permissions as one line: the boxes they hold, less a read another
 * box implies and a password reset on a container (which has none).
 */
export function permissionSummary(
  t: TFunction<"portal">,
  permissions: readonly string[],
  kind: "vm" | "container",
): string {
  const names = permissions
    .filter((p) => CHECKBOXES.includes(p))
    .filter((p) => !isImpliedBy(p, permissions))
    .filter((p) => p !== "settings.password" || kind === "vm")
    .map((p) => t(`perm.names.${p}`));
  return names.length === 0 ? t("perm.summaryNone") : names.join(", ");
}
