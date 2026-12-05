// Realm form pieces PVE and PBS share (the property-string options and the change a form sends).

/**
 * What a realm form sends Proxmox, as its own editors send it (widget-toolkit
 * window/AuthEdit*.js): only what moved, an emptied text field or an unticked
 * box as a delete. Proxmox clears the default flag of a realm whose change does not
 * send default=true, so a realm that stays the default sends it again.
 */
export interface RealmChange {
  set: Record<string, string | boolean | number>;
  clear: string[];
}

/**
 * Whether a form has moved at all. The default flag a default realm sends again
 * is not a change; ticking or unticking it is.
 */
export function isEmptyChange(
  change: RealmChange,
  openedDefault: boolean | undefined,
  draftDefault: boolean,
) {
  const sets = Object.keys(change.set).filter((key) => key !== "default");
  return (
    sets.length === 0 &&
    change.clear.length === 0 &&
    draftDefault === (openedDefault === true)
  );
}

export function textChange(
  change: RealmChange,
  key: string,
  before: string | undefined,
  now: string,
) {
  const next = now.trim();
  if (next === (before ?? "")) return;
  if (next === "") change.clear.push(key);
  else change.set[key] = next;
}

export function flagChange(
  change: RealmChange,
  key: string,
  before: boolean | undefined,
  now: boolean,
) {
  if (now === (before === true)) return;
  if (now) change.set[key] = true;
  else change.clear.push(key);
}

/** The body of a save: the change's sets, its clears as delete, and the read's token. */
export function realmChangeBody(change: RealmChange, saveToken: string) {
  return {
    ...change.set,
    ...(change.clear.length > 0 ? { delete: change.clear } : {}),
    save_token: saveToken,
  };
}

/** A property string, "a=1,b=2", as PBS keeps sync-attributes and sync-defaults-options. */
export function parsePropertyString(
  value: string | undefined,
): Map<string, string> {
  const out = new Map<string, string>();
  for (const part of (value ?? "").split(",")) {
    const eq = part.indexOf("=");
    if (eq > 0) out.set(part.slice(0, eq).trim(), part.slice(eq + 1).trim());
  }
  return out;
}

/** The property string of the entries that have a value, in the order they were kept. */
export function printPropertyString(entries: Map<string, string>): string {
  return [...entries]
    .filter(([, v]) => v !== "")
    .map(([k, v]) => `${k}=${v}`)
    .join(",");
}

export const REMOVE_VANISHED = ["acl", "entry", "properties"] as const;
export type RemoveVanished = (typeof REMOVE_VANISHED)[number];

/** The ticked options as PBS's remove-vanished takes them, in PBS's order. */
export function joinRemoveVanished(ticked: ReadonlySet<string>): string {
  return REMOVE_VANISHED.filter((o) => ticked.has(o)).join(";");
}

export function enableNewOf(value: string | undefined): "" | "true" | "false" {
  if (value === undefined || value === "") return "";
  return value === "0" || value === "false" ? "false" : "true";
}

/** The sync options a realm keeps as its defaults (sync-defaults-options). */
export function syncDefaults(options: string | undefined) {
  const map = parsePropertyString(options);
  return {
    enableNew: enableNewOf(map.get("enable-new")),
    removeVanished: new Set(
      (map.get("remove-vanished") ?? "").split(";").filter((o) => o !== ""),
    ),
  };
}
