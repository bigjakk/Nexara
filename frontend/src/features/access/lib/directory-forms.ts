import {
  flagChange,
  joinRemoveVanished,
  parsePropertyString,
  printPropertyString,
  syncDefaults,
  textChange,
  type RealmChange,
} from "@/components/realms/realm-forms";
import type { AccessDomainDetail } from "../api/access-queries";
import {
  isEmptyRealmChange,
  tfaChange,
  tfaDraft,
  tfaValue,
  type TfaDraft,
} from "./realm-forms";

// ── LDAP and Active Directory ──────────────────────────────────────────

export type DirectoryKind = "ldap" | "ad";

export interface DirectoryDraft {
  realm: string;
  default: boolean;
  baseDn: string;
  userAttr: string;
  domain: string;
  caseSensitive: boolean;
  server1: string;
  server2: string;
  port: string;
  /** "" is Proxmox's default, plain LDAP. */
  mode: "" | "ldap" | "ldap+starttls" | "ldaps";
  verify: boolean;
  comment: string;
  tfa: TfaDraft;
  checkConnection: boolean;
  bindDn: string;
  password: string;
  email: string;
  groupNameAttr: string;
  scope: "" | "users" | "groups" | "both";
  userClasses: string;
  groupClasses: string;
  filter: string;
  groupFilter: string;
  enableNew: "" | "true" | "false";
  removeVanished: Set<string>;
}

function modeOf(opened: AccessDomainDetail | null): DirectoryDraft["mode"] {
  const mode =
    opened?.mode ??
    (opened?.secure === undefined ? "" : opened.secure ? "ldaps" : "ldap");
  return mode === "ldap" || mode === "ldap+starttls" || mode === "ldaps"
    ? mode
    : "";
}

export function directoryDraft(
  opened: AccessDomainDetail | null,
): DirectoryDraft {
  const attrs = parsePropertyString(opened?.sync_attributes);
  const defaults = syncDefaults(opened?.["sync-defaults-options"]);
  const scope = parsePropertyString(opened?.["sync-defaults-options"]).get(
    "scope",
  );
  return {
    realm: opened?.realm ?? "",
    default: opened?.default === true,
    baseDn: opened?.base_dn ?? "",
    userAttr: opened?.user_attr ?? "",
    domain: opened?.domain ?? "",
    caseSensitive: opened?.["case-sensitive"] !== false,
    server1: opened?.server1 ?? "",
    server2: opened?.server2 ?? "",
    port: opened?.port === undefined ? "" : String(opened.port),
    mode: modeOf(opened),
    verify: opened?.verify === true,
    comment: opened?.comment ?? "",
    tfa: tfaDraft(opened),
    checkConnection: true,
    bindDn: opened?.bind_dn ?? "",
    password: "",
    email: attrs.get("email") ?? "",
    groupNameAttr: opened?.group_name_attr ?? "",
    scope:
      scope === "users" || scope === "groups" || scope === "both" ? scope : "",
    userClasses: opened?.user_classes ?? "",
    groupClasses: opened?.group_classes ?? "",
    filter: opened?.filter ?? "",
    groupFilter: opened?.group_filter ?? "",
    enableNew: defaults.enableNew,
    removeVanished: defaults.removeVanished,
  };
}

/** The two sync properties as AuthEditLDAP.js builds them: the keys it edits replaced, the others kept. */
export function directorySyncProperties(
  opened: AccessDomainDetail | null,
  draft: DirectoryDraft,
) {
  const attrs = parsePropertyString(opened?.sync_attributes);
  attrs.set("email", draft.email.trim());
  const defaults = parsePropertyString(opened?.["sync-defaults-options"]);
  defaults.set("scope", draft.scope);
  defaults.set(
    "enable-new",
    draft.enableNew === "" ? "" : draft.enableNew === "true" ? "1" : "0",
  );
  defaults.set("remove-vanished", joinRemoveVanished(draft.removeVanished));
  return {
    attributes: printPropertyString(attrs),
    defaults: printPropertyString(defaults),
  };
}

function portOf(text: string): number | null {
  const n = Number(text.trim());
  return text.trim() !== "" && Number.isInteger(n) ? n : null;
}

/** The port field is empty (Proxmox's default) or a number from 1 to 65535. */
export function portIsValid(text: string): boolean {
  if (text.trim() === "") return true;
  const n = portOf(text);
  return n !== null && n >= 1 && n <= 65535;
}

export const isTls = (mode: DirectoryDraft["mode"]) =>
  mode === "ldap+starttls" || mode === "ldaps";

/**
 * Whether the stored bind password would go somewhere new: the server, fallback,
 * port, mode, certificate check or bind user changed. Proxmox never says whether
 * one is stored, so it is assumed: the edit enters it again or, with no bind
 * user, removes it.
 */
export function directoryNeedsPassword(
  opened: AccessDomainDetail,
  draft: DirectoryDraft,
): boolean {
  return (
    draft.server1.trim() !== (opened.server1 ?? "") ||
    draft.server2.trim() !== (opened.server2 ?? "") ||
    draft.port.trim() !==
      (opened.port === undefined ? "" : String(opened.port)) ||
    draft.mode !== modeOf(opened) ||
    (isTls(draft.mode) && draft.verify) !==
      (isTls(modeOf(opened)) && opened.verify === true) ||
    draft.bindDn.trim() !== (opened.bind_dn ?? "")
  );
}

/** A new realm's body: what is filled in, as Proxmox's Add sends it. */
export function directoryCreateBody(
  kind: DirectoryKind,
  draft: DirectoryDraft,
  offersCheck: boolean,
): Record<string, string | boolean | number> {
  const body: Record<string, string | boolean | number> = {
    realm: draft.realm.trim(),
    type: kind,
    server1: draft.server1.trim(),
  };
  const text: [string, string][] = [
    ["server2", draft.server2],
    ["comment", draft.comment],
    ["bind_dn", draft.bindDn],
    ["password", draft.password],
    ["group_name_attr", draft.groupNameAttr],
    ["user_classes", draft.userClasses],
    ["group_classes", draft.groupClasses],
    ["filter", draft.filter],
    ["group_filter", draft.groupFilter],
    ...(kind === "ldap"
      ? ([
          ["base_dn", draft.baseDn],
          ["user_attr", draft.userAttr],
        ] as [string, string][])
      : ([["domain", draft.domain]] as [string, string][])),
  ];
  for (const [key, value] of text) {
    if (value.trim() !== "")
      body[key] = key === "password" ? value : value.trim();
  }
  const port = portOf(draft.port);
  if (port !== null) body["port"] = port;
  if (draft.mode !== "") body["mode"] = draft.mode;
  if (draft.verify && isTls(draft.mode)) body["verify"] = true;
  if (draft.default) body["default"] = true;
  if (kind === "ad" && !draft.caseSensitive) body["case-sensitive"] = false;
  const tfa = tfaValue(draft.tfa);
  if (tfa !== "") body["tfa"] = tfa;
  const sync = directorySyncProperties(null, draft);
  if (sync.attributes !== "") body["sync_attributes"] = sync.attributes;
  if (sync.defaults !== "") body["sync-defaults-options"] = sync.defaults;
  if (offersCheck) body["check_connection"] = draft.checkConnection;
  return body;
}

/**
 * An edit of an LDAP or AD realm: only what moved. A cleared bind user drops
 * the stored password with it; the password is written only when typed.
 */
export function directoryChange(
  kind: DirectoryKind,
  opened: AccessDomainDetail,
  draft: DirectoryDraft,
  offersCheck: boolean,
): RealmChange {
  const change: RealmChange = { set: {}, clear: [] };
  const server1 = draft.server1.trim();
  if (server1 !== (opened.server1 ?? "") && server1 !== "")
    change.set["server1"] = server1;
  const required: [string, string | undefined, string][] =
    kind === "ldap"
      ? [
          ["base_dn", opened.base_dn, draft.baseDn],
          ["user_attr", opened.user_attr, draft.userAttr],
        ]
      : [["domain", opened.domain, draft.domain]];
  for (const [key, before, now] of required) {
    const next = now.trim();
    if (next !== (before ?? "") && next !== "") change.set[key] = next;
  }
  textChange(change, "server2", opened.server2, draft.server2);
  textChange(change, "comment", opened.comment, draft.comment);
  textChange(change, "bind_dn", opened.bind_dn, draft.bindDn);
  textChange(
    change,
    "group_name_attr",
    opened.group_name_attr,
    draft.groupNameAttr,
  );
  textChange(change, "user_classes", opened.user_classes, draft.userClasses);
  textChange(change, "group_classes", opened.group_classes, draft.groupClasses);
  textChange(change, "filter", opened.filter, draft.filter);
  textChange(change, "group_filter", opened.group_filter, draft.groupFilter);
  const port = portOf(draft.port);
  if (port === null) {
    if (opened.port !== undefined && draft.port.trim() === "")
      change.clear.push("port");
  } else if (port !== opened.port) {
    change.set["port"] = port;
  }
  // The deprecated secure is replaced by mode, as the window does on every edit.
  const secureOnly = opened.secure !== undefined && opened.mode === undefined;
  if (opened.secure !== undefined) change.clear.push("secure");
  if (secureOnly) {
    if (draft.mode !== "") change.set["mode"] = draft.mode;
  } else if (draft.mode !== modeOf(opened)) {
    if (draft.mode !== "") change.set["mode"] = draft.mode;
    else change.clear.push("mode");
  }
  // Only when the user moved it or the mode: a realm made elsewhere can hold
  // verify=1 on plain LDAP, and clearing it unasked is a move of the credential.
  if (
    draft.verify !== (opened.verify === true) ||
    draft.mode !== modeOf(opened)
  ) {
    flagChange(
      change,
      "verify",
      opened.verify,
      draft.verify && isTls(draft.mode),
    );
  }
  flagChange(change, "default", opened.default, draft.default);
  if (
    kind === "ad" &&
    draft.caseSensitive !== (opened["case-sensitive"] !== false)
  ) {
    change.set["case-sensitive"] = draft.caseSensitive;
  }
  tfaChange(change, opened, draft.tfa);
  if (draft.password !== "") {
    change.set["password"] = draft.password;
  } else if (
    // No bind user to give a password for: it is removed, not carried to the new place.
    draft.bindDn.trim() === "" &&
    directoryNeedsPassword(opened, draft)
  ) {
    change.clear.push("password");
  }
  const sync = directorySyncProperties(opened, draft);
  textChange(
    change,
    "sync_attributes",
    printPropertyString(parsePropertyString(opened.sync_attributes)),
    sync.attributes,
  );
  textChange(
    change,
    "sync-defaults-options",
    printPropertyString(parsePropertyString(opened["sync-defaults-options"])),
    sync.defaults,
  );
  if (offersCheck && !isEmptyRealmChange(change)) {
    change.set["check_connection"] = draft.checkConnection;
  }
  return change;
}
