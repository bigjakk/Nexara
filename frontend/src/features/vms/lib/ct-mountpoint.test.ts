import { describe, it, expect } from "vitest";
import {
  buildMountPoint,
  isBackedUp,
  mountPathProblem,
  mountPointOffers,
  parseMountPoint,
  readMountPointEdit,
  type MountPointEdit,
} from "./ct-mountpoint";

describe("isBackedUp", () => {
  // mountpoint_backup_enabled: a missing backup= is off, and only a volume
  // mount point honours it; the root disk is always backed up.
  it.each([
    ["mp0", "store01:vm-9991-disk-1,mp=/data,size=8G", false],
    ["mp0", "store01:vm-9991-disk-1,mp=/data,backup=1,size=8G", true],
    ["mp1", "volume=store01:vm-9991-disk-2,mp=/srv,backup=on", true],
    ["mp2", "/mnt/shared,mp=/shared,backup=1", false],
    ["rootfs", "store01:vm-9991-disk-0,size=8G", true],
  ])("%s %j: %s", (key, raw, want) => {
    expect(isBackedUp(key, parseMountPoint(raw))).toBe(want);
  });
});

describe("buildMountPoint", () => {
  // As Proxmox prints one, with keys that have no field (shared, size and a
  // future one) and a boolean in another spelling.
  const STORED =
    "store01:vm-9991-disk-1,mp=/data,acl=on,backup=1,mountoptions=noatime;nosuid,shared=0,size=8G,future=1";

  it.each([
    "",
    "store01:vm-9991-disk-0,size=8G",
    STORED,
    "volume=store01:vm-9991-disk-1,mp=/data,backup=0,replicate=yes",
  ])("rebuilds an untouched %j to exactly what is stored", (raw) => {
    expect(buildMountPoint(readMountPointEdit(raw), raw)).toBe(raw);
  });

  it.each<[string, string, Partial<MountPointEdit>, string]>([
    [
      "appends what is ticked, in the editor's order",
      "store01:vm-9991-disk-1,mp=/data,size=8G",
      { ro: true, mountoptions: ["noatime"] },
      "store01:vm-9991-disk-1,mp=/data,size=8G,mountoptions=noatime,ro=1",
    ],
    [
      "writes a 0 only for Skip replication and ACLs Disabled",
      "store01:vm-9991-disk-1,mp=/data,size=8G",
      { skipReplication: true, acl: "0" },
      "store01:vm-9991-disk-1,mp=/data,size=8G,acl=0,replicate=0",
    ],
    [
      "removes a key unticked, set to Default or emptied, keeping the rest",
      STORED,
      { acl: "", backup: false, mountoptions: [] },
      "store01:vm-9991-disk-1,mp=/data,shared=0,size=8G,future=1",
    ],
    [
      "rewrites the path where it stands",
      STORED,
      { path: "/srv" },
      "store01:vm-9991-disk-1,mp=/srv,acl=on,backup=1,mountoptions=noatime;nosuid,shared=0,size=8G,future=1",
    ],
  ])("%s", (_name, base, change, want) => {
    const edit = { ...readMountPointEdit(base), ...change };
    expect(buildMountPoint(edit, base)).toBe(want);
  });
});

// verify_lxc_mp_string, plus the comma that would end the value early.
it.each([
  ["/data", null],
  ["/a/..b", null],
  ["", "missing"],
  ["/data,ro=1", "comma"],
  ["/a/../b", "dots"],
  ["/a/.", "dots"],
  ["../a", "dots"],
])("mountPathProblem(%j) is %s", (path, want) => {
  expect(mountPathProblem(path)).toBe(want);
});

// discard from pve-manager 8.2.9 and keepattrs from 9.1.6, and either when
// the version is not known or the stored value already uses it.
const STORED_OPTIONS =
  "store01:vm-9991-disk-1,mp=/data,mountoptions=discard,keepattrs=0";
it.each([
  ["pve-manager/8.2.8/0123abcd", "", { discard: false, keepattrs: false }],
  ["pve-manager/9.1.6/0123abcd", "", { discard: true, keepattrs: true }],
  ["", "", { discard: true, keepattrs: true }],
  [
    "pve-manager/8.2.8/0123abcd",
    STORED_OPTIONS,
    { discard: true, keepattrs: true },
  ],
])("node %j, stored %j, offers %j", (version, base, want) => {
  expect(mountPointOffers(version, base)).toEqual(want);
});
