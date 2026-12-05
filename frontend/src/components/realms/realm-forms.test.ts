import { describe, expect, it } from "vitest";
import {
  flagChange,
  joinRemoveVanished,
  syncDefaults,
  textChange,
  type RealmChange,
} from "./realm-forms";

describe("shared realm form pieces", () => {
  it("reads the sync defaults and joins remove-vanished in Proxmox's order", () => {
    const d = syncDefaults("enable-new=0,remove-vanished=properties;acl");
    expect(d.enableNew).toBe("false");
    expect(joinRemoveVanished(d.removeVanished)).toBe("acl;properties");
    expect(syncDefaults(undefined).enableNew).toBe("");
  });

  it("an emptied text and an unticked box are deletes, equal values are not changes", () => {
    const c: RealmChange = { set: {}, clear: [] };
    textChange(c, "comment", "c1", " ");
    textChange(c, "scopes", "email", "email");
    flagChange(c, "autocreate", true, false);
    flagChange(c, "verify", undefined, true);
    expect(c).toEqual({
      set: { verify: true },
      clear: ["comment", "autocreate"],
    });
  });
});
