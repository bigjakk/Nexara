import { describe, expect, it } from "vitest";

import { tokenRegenerateSupported } from "./tokens";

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
