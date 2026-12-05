import { describe, expect, it } from "vitest";
import type {
  PBSLDAPRealmRead,
  PBSOpenIDRealmRead,
} from "../api/pbs-realm-queries";
import {
  directoryNeedsPassword,
  directoryRealmChange,
  directoryRealmDraft,
  isEmptyChange,
  openIdRealmChange,
  openIdRealmCreateBody,
  openIdRealmDraft,
  realmChangeBody,
} from "./realm-forms";

const OPENED: PBSOpenIDRealmRead = {
  realm: "realm01",
  "issuer-url": "https://192.0.2.50",
  "client-id": "client01",
  "client-key-set": true,
  autocreate: true,
  scopes: "email",
  comment: "c1",
  default: true,
  save_token: "v1.token01",
};

describe("realm forms", () => {
  it.each([
    {
      name: "an untouched default realm sends the default again and nothing else",
      edit: {},
      set: { default: true },
      clear: [],
      empty: true,
    },
    {
      name: "the client key is written only when typed",
      edit: { clientKey: "key-sentinel" },
      set: { "client-key": "key-sentinel", default: true },
      clear: [],
      empty: false,
    },
    {
      name: "an emptied text field and an unticked box are deletes",
      edit: { scopes: " ", autocreate: false },
      set: { default: true },
      clear: ["autocreate", "scopes"],
      empty: false,
    },
    {
      name: "unticking the default sends neither default nor delete",
      edit: { default: false },
      set: {},
      clear: [],
      empty: false,
    },
  ])("$name", ({ edit, set, clear, empty }) => {
    const draft = { ...openIdRealmDraft(OPENED), ...edit };
    const change = openIdRealmChange(OPENED, draft);
    expect(change.set).toEqual(set);
    expect([...change.clear].sort()).toEqual(clear);
    expect(isEmptyChange(change, OPENED.default, draft.default)).toBe(empty);
    expect(realmChangeBody(change, "v1.token01").save_token).toBe("v1.token01");
  });

  it("a new realm sends what is filled in", () => {
    const body = openIdRealmCreateBody({
      ...openIdRealmDraft(null),
      realm: " realm02 ",
      issuerUrl: "https://192.0.2.51",
      clientId: "client02",
      autocreate: true,
    });
    expect(body).toEqual({
      realm: "realm02",
      "issuer-url": "https://192.0.2.51",
      "client-id": "client02",
      autocreate: true,
    });
  });
});

const LDAP: PBSLDAPRealmRead = {
  realm: "realm02",
  type: "ldap",
  server1: "192.0.2.60",
  "base-dn": "dc=example,dc=com",
  "user-attr": "uid",
  "bind-dn": "cn=user,dc=example,dc=com",
  "sync-attributes": "email=mail",
  "sync-defaults-options": "enable-new=true,remove-vanished=acl",
  save_token: "v1.token01",
};

describe("directory realm forms", () => {
  it.each([
    {
      name: "an untouched realm moves nothing, whatever spelling its sync options use",
      edit: {},
      set: {},
      clear: [],
    },
    {
      name: "Anonymous Search clears the bind DN and the stored password",
      edit: { anonymous: true },
      set: {},
      clear: ["bind-dn", "password"],
    },
    {
      name: "the bind password and the attributes are written when changed",
      edit: { password: "pw-sentinel", firstname: "givenName" },
      set: {
        password: "pw-sentinel",
        "sync-attributes": "email=mail,firstname=givenName",
      },
      clear: [],
    },
    {
      name: "a new server with no bind account removes the stored password",
      edit: { anonymous: true, server1: "192.0.2.61" },
      set: { server1: "192.0.2.61" },
      clear: ["bind-dn", "password"],
    },
    {
      name: "removing the last vanished option rewrites the defaults, keeping the rest",
      edit: { removeVanished: new Set<string>() },
      set: { "sync-defaults-options": "enable-new=true" },
      clear: [],
    },
  ])("$name", ({ edit, set, clear }) => {
    const draft = { ...directoryRealmDraft(LDAP), ...edit };
    const change = directoryRealmChange("ldap", LDAP, draft);
    expect(change.set).toEqual(set);
    expect([...change.clear].sort()).toEqual(clear);
  });
});

describe("directoryNeedsPassword", () => {
  it.each([
    { name: "a comment alone", edit: { comment: "c1" }, needs: false },
    { name: "a new server", edit: { server1: "192.0.2.61" }, needs: true },
    { name: "a new port", edit: { port: "636" }, needs: true },
    { name: "a new mode", edit: { mode: "ldaps" }, needs: true },
    { name: "a new bind account", edit: { bindDn: "cn=other" }, needs: true },
    {
      name: "a new server with no bind account still has a password to carry",
      edit: { anonymous: true, server1: "192.0.2.61" },
      needs: true,
    },
  ])("$name", ({ edit, needs }) => {
    const draft = { ...directoryRealmDraft(LDAP), ...edit };
    expect(directoryNeedsPassword(LDAP, draft)).toBe(needs);
  });
});
