import { describe, expect, it } from "vitest";

import type { AccessPermissions } from "../api/access-queries";
import { mayReadPermissionsOf, tokenRegenerateSupported } from "./tokens";

// Proxmox's Regenerate arrived in pve-manager 9.1.10 (access-control 9.1.0);
// a node whose version is not known does not hold it back.
describe("tokenRegenerateSupported", () => {
  it.each<[string, string[], boolean]>([
    ["a node at 9.1.9", ["pve-manager/9.1.9/0123456789abcdef"], false],
    ["every node at 9.1.10", ["pve-manager/9.1.10/0123456789abcdef"], true],
    ["a node at 9.3.1", ["pve-manager/9.3.1/0123456789abcdef"], true],
    ["a node whose version is not known", [""], true],
    ["one node older than the rest", ["9.3.1", "9.1.9"], false],
  ])("%s", (_name, versions, offered) => {
    expect(tokenRegenerateSupported(versions)).toBe(offered);
  });
});

// Proxmox answers another id's permissions only with Sys.Audit on /access, but
// its own; a token is never its user there (API2/AccessControl.pm permissions).
describe("mayReadPermissionsOf", () => {
  const OWN = "nexara@pve!nexara";
  const AUDIT = { "/access": { "Sys.Audit": false } };
  const NONE = { "/": { "VM.Audit": true } };
  it.each<[string, AccessPermissions | undefined, string, boolean]>([
    ["with Sys.Audit on /access", AUDIT, "alice@pve", true],
    ["without it", NONE, "alice@pve", false],
    ["without it, of Nexara's own token", NONE, OWN, true],
    ["without it, of that token's user", NONE, "nexara@pve", false],
    ["before the privilege map is read", undefined, "alice@pve", true],
  ])("%s", (_name, privileges, id, may) => {
    expect(mayReadPermissionsOf(privileges, id, OWN)).toBe(may);
  });
});
