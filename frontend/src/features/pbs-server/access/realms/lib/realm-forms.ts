import type {
  PBSLDAPRealmRead,
  PBSOpenIDRealmRead,
  PBSSimpleRealmRead,
} from "../api/pbs-realm-queries";
import {
  enableNewOf,
  flagChange,
  joinRemoveVanished,
  parsePropertyString,
  printPropertyString,
  syncDefaults,
  textChange,
  type RealmChange,
} from "@/components/realms/realm-forms";

// What the PBS dialogs and tests import from here, now kept in components/realms.
export {
  REMOVE_VANISHED,
  isEmptyChange,
  joinRemoveVanished,
  parsePropertyString,
  printPropertyString,
  realmChangeBody,
  syncDefaults,
  type RealmChange,
} from "@/components/realms/realm-forms";

export interface SimpleRealmDraft {
  comment: string;
  default: boolean;
}

export function simpleRealmDraft(opened: PBSSimpleRealmRead): SimpleRealmDraft {
  return { comment: opened.comment ?? "", default: opened.default === true };
}

export function simpleRealmChange(
  opened: PBSSimpleRealmRead,
  draft: SimpleRealmDraft,
): RealmChange {
  const change: RealmChange = { set: {}, clear: [] };
  textChange(change, "comment", opened.comment, draft.comment);
  // Kept or newly made the default: sent. Unticked: left out, which PBS reads as clearing it.
  if (draft.default) change.set["default"] = true;
  return change;
}

export interface OpenIDRealmDraft {
  realm: string;
  issuerUrl: string;
  clientId: string;
  clientKey: string;
  autocreate: boolean;
  usernameClaim: string;
  scopes: string;
  prompt: string;
  acrValues: string;
  audiences: string;
  comment: string;
  default: boolean;
  /** Remove the stored key on save (an edit's; PBS's emptied field). */
  clearKey: boolean;
}

export function openIdRealmDraft(
  opened: PBSOpenIDRealmRead | null,
): OpenIDRealmDraft {
  return {
    realm: opened?.realm ?? "",
    issuerUrl: opened?.["issuer-url"] ?? "",
    clientId: opened?.["client-id"] ?? "",
    clientKey: "",
    clearKey: false,
    autocreate: opened?.autocreate === true,
    usernameClaim: opened?.["username-claim"] ?? "",
    scopes: opened?.scopes ?? "",
    prompt: opened?.prompt ?? "",
    acrValues: opened?.["acr-values"] ?? "",
    audiences: opened?.audiences ?? "",
    comment: opened?.comment ?? "",
    default: opened?.default === true,
  };
}

/** The fields of a new realm: what is filled in, as PBS's Add sends it. */
export function openIdRealmCreateBody(
  draft: OpenIDRealmDraft,
): Record<string, string | boolean> {
  const body: Record<string, string | boolean> = {
    realm: draft.realm.trim(),
    "issuer-url": draft.issuerUrl.trim(),
    "client-id": draft.clientId.trim(),
  };
  const text: [string, string][] = [
    ["client-key", draft.clientKey],
    ["username-claim", draft.usernameClaim],
    ["scopes", draft.scopes],
    ["prompt", draft.prompt],
    ["acr-values", draft.acrValues],
    ["audiences", draft.audiences],
    ["comment", draft.comment],
  ];
  for (const [key, value] of text) {
    if (value.trim() !== "") body[key] = value.trim();
  }
  if (draft.autocreate) body["autocreate"] = true;
  if (draft.default) body["default"] = true;
  return body;
}

/**
 * An edit: the client key is written only when typed, and kept when empty
 * unless the edit clears it.
 */
export function openIdRealmChange(
  opened: PBSOpenIDRealmRead,
  draft: OpenIDRealmDraft,
): RealmChange {
  const change: RealmChange = { set: {}, clear: [] };
  const issuer = draft.issuerUrl.trim();
  if (issuer !== opened["issuer-url"] && issuer !== "") {
    change.set["issuer-url"] = issuer;
  }
  const clientId = draft.clientId.trim();
  if (clientId !== opened["client-id"] && clientId !== "") {
    change.set["client-id"] = clientId;
  }
  if (draft.clientKey !== "") change.set["client-key"] = draft.clientKey;
  else if (draft.clearKey && opened["client-key-set"])
    change.clear.push("client-key");
  flagChange(change, "autocreate", opened.autocreate, draft.autocreate);
  textChange(change, "scopes", opened.scopes, draft.scopes);
  textChange(change, "prompt", opened.prompt, draft.prompt);
  textChange(change, "acr-values", opened["acr-values"], draft.acrValues);
  textChange(change, "audiences", opened.audiences, draft.audiences);
  textChange(change, "comment", opened.comment, draft.comment);
  if (draft.default) change.set["default"] = true;
  return change;
}

export interface DirectoryRealmDraft {
  realm: string;
  default: boolean;
  baseDn: string;
  userAttr: string;
  anonymous: boolean;
  bindDn: string;
  password: string;
  server1: string;
  server2: string;
  port: string;
  mode: string;
  verify: boolean;
  comment: string;
  firstname: string;
  lastname: string;
  email: string;
  userClasses: string;
  filter: string;
  enableNew: "" | "true" | "false";
  removeVanished: Set<string>;
}

export function directoryRealmDraft(
  opened: PBSLDAPRealmRead | null,
): DirectoryRealmDraft {
  const attrs = parsePropertyString(opened?.["sync-attributes"]);
  const defaults = syncDefaults(opened?.["sync-defaults-options"]);
  return {
    realm: opened?.realm ?? "",
    default: opened?.default === true,
    baseDn: opened?.["base-dn"] ?? "",
    userAttr: opened?.["user-attr"] ?? "",
    anonymous: (opened?.["bind-dn"] ?? "") === "",
    bindDn: opened?.["bind-dn"] ?? "",
    password: "",
    server1: opened?.server1 ?? "",
    server2: opened?.server2 ?? "",
    port: opened?.port === undefined ? "" : String(opened.port),
    mode: opened?.mode ?? "ldap",
    verify: opened?.verify === true,
    comment: opened?.comment ?? "",
    firstname: attrs.get("firstname") ?? "",
    lastname: attrs.get("lastname") ?? "",
    email: attrs.get("email") ?? "",
    userClasses: opened?.["user-classes"] ?? "",
    filter: opened?.filter ?? "",
    enableNew: defaults.enableNew,
    removeVanished: defaults.removeVanished,
  };
}

/**
 * The two sync properties as the form builds them (AuthEditLDAP.js onGetValues):
 * the attributes it edits are replaced and any other kept as they were.
 */
export function syncProperties(
  opened: PBSLDAPRealmRead | null,
  draft: DirectoryRealmDraft,
) {
  const attrs = parsePropertyString(opened?.["sync-attributes"]);
  for (const key of ["firstname", "lastname", "email"] as const) {
    attrs.set(key, draft[key].trim());
  }
  const defaults = parsePropertyString(opened?.["sync-defaults-options"]);
  // A value the form reads the same as the stored one keeps its spelling.
  if (draft.enableNew !== enableNewOf(defaults.get("enable-new"))) {
    defaults.set(
      "enable-new",
      draft.enableNew === "" ? "" : draft.enableNew === "true" ? "1" : "0",
    );
  }
  const stored = syncDefaults(opened?.["sync-defaults-options"]).removeVanished;
  if (joinRemoveVanished(draft.removeVanished) !== joinRemoveVanished(stored)) {
    defaults.set("remove-vanished", joinRemoveVanished(draft.removeVanished));
  }
  return {
    attributes: printPropertyString(attrs),
    defaults: printPropertyString(defaults),
  };
}

function portOf(text: string): number | null {
  const n = Number(text.trim());
  return text.trim() !== "" && Number.isInteger(n) ? n : null;
}

/** The port field is empty (PBS's default) or a number from 1 to 65535. */
export function portIsValid(text: string): boolean {
  if (text.trim() === "") return true;
  const n = portOf(text);
  return n !== null && n >= 1 && n <= 65535;
}

/** The fields of a new LDAP or AD realm: what is filled in. */
export function directoryRealmCreateBody(
  kind: "ldap" | "ad",
  draft: DirectoryRealmDraft,
): Record<string, string | boolean | number> {
  const body: Record<string, string | boolean | number> = {
    realm: draft.realm.trim(),
    server1: draft.server1.trim(),
    mode: draft.mode,
  };
  const text: [string, string][] = [
    ["server2", draft.server2],
    ["base-dn", draft.baseDn],
    ["comment", draft.comment],
    ["user-classes", draft.userClasses],
    ["filter", draft.filter],
  ];
  if (kind === "ldap") text.push(["user-attr", draft.userAttr]);
  if (!draft.anonymous) {
    text.push(["bind-dn", draft.bindDn], ["password", draft.password]);
  }
  for (const [key, value] of text) {
    if (value.trim() !== "") body[key] = value.trim();
  }
  const port = portOf(draft.port);
  if (port !== null) body["port"] = port;
  if (draft.verify && draft.mode !== "ldap") body["verify"] = true;
  if (draft.default) body["default"] = true;
  const sync = syncProperties(null, draft);
  if (sync.attributes !== "") body["sync-attributes"] = sync.attributes;
  if (sync.defaults !== "") body["sync-defaults-options"] = sync.defaults;
  return body;
}

/**
 * An edit of an LDAP or AD realm: only what moved. Anonymous Search deletes the
 * bind DN and the stored password, as PBS's own window does; the bind password is
 * written only when typed.
 */
export function directoryRealmChange(
  kind: "ldap" | "ad",
  opened: PBSLDAPRealmRead,
  draft: DirectoryRealmDraft,
): RealmChange {
  const change: RealmChange = { set: {}, clear: [] };
  const server1 = draft.server1.trim();
  if (server1 !== opened.server1 && server1 !== "")
    change.set["server1"] = server1;
  textChange(change, "server2", opened.server2, draft.server2);
  textChange(change, "comment", opened.comment, draft.comment);
  textChange(change, "filter", opened.filter, draft.filter);
  textChange(change, "user-classes", opened["user-classes"], draft.userClasses);
  const baseDn = draft.baseDn.trim();
  if (baseDn !== (opened["base-dn"] ?? "") && baseDn !== "") {
    change.set["base-dn"] = baseDn;
  }
  const userAttr = draft.userAttr.trim();
  if (
    kind === "ldap" &&
    userAttr !== (opened["user-attr"] ?? "") &&
    userAttr !== ""
  ) {
    change.set["user-attr"] = userAttr;
  }
  const port = portOf(draft.port);
  if (port === null) {
    if (opened.port !== undefined && draft.port.trim() === "")
      change.clear.push("port");
  } else if (port !== opened.port) {
    change.set["port"] = port;
  }
  if (draft.mode !== (opened.mode ?? "ldap")) change.set["mode"] = draft.mode;
  // The window disables Verify Certificate for plain LDAP and then does not send it.
  if (draft.mode !== "ldap")
    flagChange(change, "verify", opened.verify, draft.verify);
  if (draft.anonymous) {
    if ((opened["bind-dn"] ?? "") !== "")
      change.clear.push("bind-dn", "password");
  } else {
    const bindDn = draft.bindDn.trim();
    if (bindDn !== (opened["bind-dn"] ?? "") && bindDn !== "") {
      change.set["bind-dn"] = bindDn;
    }
    if (draft.password !== "") change.set["password"] = draft.password;
  }
  // No bind account to give a password for: it is removed, not carried to the new place.
  if (
    (draft.anonymous || draft.bindDn.trim() === "") &&
    draft.password === "" &&
    directoryNeedsPassword(opened, draft) &&
    !change.clear.includes("password")
  ) {
    change.clear.push("password");
  }
  const sync = syncProperties(opened, draft);
  textChange(
    change,
    "sync-attributes",
    printPropertyString(parsePropertyString(opened["sync-attributes"])),
    sync.attributes,
  );
  textChange(
    change,
    "sync-defaults-options",
    printPropertyString(parsePropertyString(opened["sync-defaults-options"])),
    sync.defaults,
  );
  if (draft.default) change.set["default"] = true;
  return change;
}

/**
 * Whether PBS would bind with the stored password to somewhere new: the server,
 * port, mode, certificate check or bind account changed. PBS never says whether
 * a password is stored, and binds with it even when the bind DN is empty, so one
 * is assumed: the edit has to enter it again, or, with no bind account, remove
 * it (the server refuses it otherwise).
 */
export function directoryNeedsPassword(
  opened: PBSLDAPRealmRead,
  draft: DirectoryRealmDraft,
): boolean {
  const bindNow = draft.anonymous ? "" : draft.bindDn.trim();
  const verifyNow =
    draft.mode !== "ldap" ? draft.verify : opened.verify === true;
  return (
    draft.server1.trim() !== opened.server1 ||
    draft.server2.trim() !== (opened.server2 ?? "") ||
    draft.port.trim() !==
      (opened.port === undefined ? "" : String(opened.port)) ||
    draft.mode !== (opened.mode ?? "ldap") ||
    verifyNow !== (opened.verify === true) ||
    bindNow !== (opened["bind-dn"] ?? "")
  );
}
