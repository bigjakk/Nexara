import { describe, expect, it } from "vitest";
import {
  failedOnIdentity,
  identityOffer,
  uidOfConfig,
  uidOfMeta,
  type UidRead,
} from "./guest-identity";

const A = "aaaaaaaaaaaaaaaaaaaa";
const B = "bbbbbbbbbbbbbbbbbbbb";

// Read as pve-guest-common reads them: a malformed or repeated uid is none,
// and a backup's last meta line before any section counts.
describe("uidOfMeta / uidOfConfig", () => {
  it.each([
    [`creation-qemu=9.2.0,ctime=1700000000,rtime=1700000000000,uid=${A}`, A],
    ["ctime=1700000000", null],
    ["uid=ABCDEFGHIJKLMNOPQRST", null],
    [`uid=${A},uid=${A}`, null],
  ])("meta %s has the uid %s", (meta, uid) => {
    expect(uidOfMeta(meta)).toBe(uid);
  });

  it.each([
    [`meta: uid=${B}\nname: linux01\nmeta: uid=${A}\n`, A],
    [`name: linux01\n[snap1]\nmeta: uid=${A}\n`, null],
  ])("config %j has the uid %s", (config, uid) => {
    expect(uidOfConfig(config)).toBe(uid);
  });
});

// Proxmox's Restore window: the opt-in for a known mismatch, or when a uid
// could not be read; nothing when either side has none or both agree.
describe("identityOffer", () => {
  const read = (uid: string | null): UidRead => ({ state: "read", uid });
  it.each<[string, string, UidRead, UidRead]>([
    ["different uids", "mismatch", read(A), read(B)],
    ["the same uid", "none", read(A), read(A)],
    ["a backup with no uid", "none", read(null), read(B)],
    ["a guest with no uid", "none", read(A), read(null)],
    ["an unreadable backup", "unknown", { state: "unreadable" }, read(B)],
    ["an unreadable guest", "unknown", read(A), { state: "unreadable" }],
    ["a backup still being read", "pending", { state: "reading" }, read(B)],
    ["a guest still being read", "pending", read(A), { state: "reading" }],
  ])("%s: %s", (_, offer, backup, guest) => {
    expect(identityOffer(backup, guest)).toBe(offer);
  });
});

describe("failedOnIdentity", () => {
  it.each([
    [
      `backup belongs to another guest: its uid '${A}' differs from uid '${B}' of the existing VM 101 - use 'allow-identity-mismatch' to overwrite the VM anyway`,
      true,
    ],
    [
      `The backup is of another guest: its uid ${A} is not linux01's, ${B}. Nothing was changed; allow_identity_mismatch overwrites it anyway.`,
      true,
    ],
    ["can't overwrite running container", false],
  ])("%s: %s", (exitStatus, failed) => {
    expect(failedOnIdentity(exitStatus)).toBe(failed);
  });
});
