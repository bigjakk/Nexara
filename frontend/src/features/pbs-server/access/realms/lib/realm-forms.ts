import type {
  PBSOpenIDRealmRead,
  PBSSimpleRealmRead,
} from "../api/pbs-realm-queries";

/**
 * What a realm form sends PBS, as PBS's own editors send it (widget-toolkit
 * window/AuthEdit*.js): only what moved, an emptied text field or an unticked
 * box as a delete. PBS clears the default flag of a realm whose change does not
 * send default=true, so a realm that stays the default sends it again.
 */
export interface RealmChange {
  set: Record<string, string | boolean>;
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

function textChange(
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

function flagChange(
  change: RealmChange,
  key: string,
  before: boolean | undefined,
  now: boolean,
) {
  if (now === (before === true)) return;
  if (now) change.set[key] = true;
  else change.clear.push(key);
}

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
}

export function openIdRealmDraft(
  opened: PBSOpenIDRealmRead | null,
): OpenIDRealmDraft {
  return {
    realm: opened?.realm ?? "",
    issuerUrl: opened?.["issuer-url"] ?? "",
    clientId: opened?.["client-id"] ?? "",
    clientKey: "",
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

/** An edit: the client key is written only when typed, and kept when empty. */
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
  flagChange(change, "autocreate", opened.autocreate, draft.autocreate);
  textChange(change, "scopes", opened.scopes, draft.scopes);
  textChange(change, "prompt", opened.prompt, draft.prompt);
  textChange(change, "acr-values", opened["acr-values"], draft.acrValues);
  textChange(change, "audiences", opened.audiences, draft.audiences);
  textChange(change, "comment", opened.comment, draft.comment);
  if (draft.default) change.set["default"] = true;
  return change;
}

/** The body of a save: the change's sets, its clears as delete, and the read's token. */
export function realmChangeBody(change: RealmChange, saveToken: string) {
  return {
    ...change.set,
    ...(change.clear.length > 0 ? { delete: change.clear } : {}),
    save_token: saveToken,
  };
}
