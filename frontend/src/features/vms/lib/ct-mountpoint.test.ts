import { describe, it, expect } from "vitest";
import { isBackedUp, parseMountPoint } from "./ct-mountpoint";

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
