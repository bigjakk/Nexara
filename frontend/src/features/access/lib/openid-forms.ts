import {
  flagChange,
  textChange,
  type RealmChange,
} from "@/components/realms/realm-forms";
import type { AccessDomainDetail } from "../api/access-queries";

// ── OpenID Connect ─────────────────────────────────────────────────────

export interface OpenIdDraft {
  realm: string;
  issuerUrl: string;
  clientId: string;
  clientKey: string;
  /** Remove the stored key on save (an edit's; Proxmox's emptied field). */
  clearKey: boolean;
  scopes: string;
  autocreate: boolean;
  usernameClaim: string;
  groupsAutocreate: boolean;
  groupsClaim: string;
  groupsOverwrite: boolean;
  prompt: string;
  acrValues: string;
  queryUserinfo: boolean;
  audiences: string;
  comment: string;
  default: boolean;
}

export function openIdDraft(opened: AccessDomainDetail | null): OpenIdDraft {
  return {
    realm: opened?.realm ?? "",
    issuerUrl: opened?.["issuer-url"] ?? "",
    clientId: opened?.["client-id"] ?? "",
    clientKey: "",
    clearKey: false,
    scopes: opened?.scopes ?? "",
    autocreate: opened?.autocreate === true,
    usernameClaim: opened?.["username-claim"] ?? "",
    groupsAutocreate: opened?.["groups-autocreate"] === true,
    groupsClaim: opened?.["groups-claim"] ?? "",
    groupsOverwrite: opened?.["groups-overwrite"] === true,
    prompt: opened?.prompt ?? "",
    acrValues: opened?.["acr-values"] ?? "",
    queryUserinfo: opened?.["query-userinfo"] !== false,
    audiences: opened?.audiences ?? "",
    comment: opened?.comment ?? "",
    default: opened?.default === true,
  };
}

export interface OpenIdOffers {
  groups: boolean;
  audiences: boolean;
}

/** A new realm's body: what is filled in; a default stays unsent. */
export function openIdCreateBody(
  draft: OpenIdDraft,
  offers: OpenIdOffers,
): Record<string, string | boolean> {
  const body: Record<string, string | boolean> = {
    realm: draft.realm.trim(),
    type: "openid",
    "issuer-url": draft.issuerUrl.trim(),
    "client-id": draft.clientId.trim(),
  };
  const text: [string, string, boolean][] = [
    ["client-key", draft.clientKey, true],
    ["scopes", draft.scopes, true],
    ["username-claim", draft.usernameClaim, true],
    ["prompt", draft.prompt, true],
    ["acr-values", draft.acrValues, true],
    ["comment", draft.comment, true],
    ["groups-claim", draft.groupsClaim, offers.groups],
    ["audiences", draft.audiences, offers.audiences],
  ];
  for (const [key, value, offered] of text) {
    if (offered && value.trim() !== "") {
      body[key] = key === "client-key" ? value : value.trim();
    }
  }
  if (draft.autocreate) body["autocreate"] = true;
  if (draft.default) body["default"] = true;
  if (offers.groups) {
    if (draft.groupsAutocreate) body["groups-autocreate"] = true;
    if (draft.groupsOverwrite) body["groups-overwrite"] = true;
    if (!draft.queryUserinfo) body["query-userinfo"] = false;
  }
  return body;
}

/**
 * An edit: the client key is written only when typed, and kept when empty
 * unless the edit clears it.
 */
export function openIdChange(
  opened: AccessDomainDetail,
  draft: OpenIdDraft,
  offers: OpenIdOffers,
): RealmChange {
  const change: RealmChange = { set: {}, clear: [] };
  const issuer = draft.issuerUrl.trim();
  if (issuer !== (opened["issuer-url"] ?? "") && issuer !== "")
    change.set["issuer-url"] = issuer;
  const clientId = draft.clientId.trim();
  if (clientId !== (opened["client-id"] ?? "") && clientId !== "")
    change.set["client-id"] = clientId;
  if (draft.clientKey !== "") change.set["client-key"] = draft.clientKey;
  else if (
    draft.clearKey ||
    // No key stored to enter again: the server still assumes one, so it is cleared.
    (issuer !== (opened["issuer-url"] ?? "") &&
      issuer !== "" &&
      opened.client_key_set === false)
  ) {
    change.clear.push("client-key");
  }
  textChange(change, "scopes", opened.scopes, draft.scopes);
  textChange(change, "prompt", opened.prompt, draft.prompt);
  textChange(change, "acr-values", opened["acr-values"], draft.acrValues);
  textChange(change, "comment", opened.comment, draft.comment);
  flagChange(change, "autocreate", opened.autocreate, draft.autocreate);
  flagChange(change, "default", opened.default, draft.default);
  if (offers.groups) {
    textChange(
      change,
      "groups-claim",
      opened["groups-claim"],
      draft.groupsClaim,
    );
    flagChange(
      change,
      "groups-autocreate",
      opened["groups-autocreate"],
      draft.groupsAutocreate,
    );
    flagChange(
      change,
      "groups-overwrite",
      opened["groups-overwrite"],
      draft.groupsOverwrite,
    );
    if (draft.queryUserinfo !== (opened["query-userinfo"] !== false)) {
      change.set["query-userinfo"] = draft.queryUserinfo;
    }
  }
  if (offers.audiences)
    textChange(change, "audiences", opened.audiences, draft.audiences);
  return change;
}
