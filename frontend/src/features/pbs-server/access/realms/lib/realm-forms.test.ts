import { describe, expect, it } from "vitest";
import type { PBSOpenIDRealmRead } from "../api/pbs-realm-queries";
import {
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
