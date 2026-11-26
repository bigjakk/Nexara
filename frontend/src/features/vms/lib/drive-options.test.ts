import { describe, expect, it } from "vitest";
import {
  buildDriveOptions,
  driveLimitProblem,
  newDriveOptions,
  parseDriveOptions,
  type DriveOptions,
} from "./drive-options";

// 09.10: Save rebuilt a disk from a partial model. Only what was edited may
// change; serial, wwn and the rest keep their bytes and their place.
const STORED =
  "store01:vm-101-disk-0,serial=disk01,cache=writeback,mbps_rd=20,backup=0,wwn=0x5000c500a1b2c3d4,size=32G";

describe("buildDriveOptions on a stored drive", () => {
  it.each<[string, string, (o: DriveOptions) => void, string]>([
    ["left alone, it is what is stored", "scsi", () => undefined, STORED],
    [
      "a limit set is appended, one changed is rewritten where it stands",
      "scsi",
      (o) => {
        o.limits.iops_wr = "100";
        o.limits.mbps_rd = "50";
      },
      "store01:vm-101-disk-0,serial=disk01,cache=writeback,mbps_rd=50,backup=0,wwn=0x5000c500a1b2c3d4,size=32G,iops_wr=100",
    ],
    [
      "a limit emptied and Default cache delete their keys; Backup on deletes backup=0",
      "scsi",
      (o) => {
        o.limits.mbps_rd = "";
        o.cache = "";
        o.backup = true;
      },
      "store01:vm-101-disk-0,serial=disk01,wwn=0x5000c500a1b2c3d4,size=32G",
    ],
    [
      "flags are written as 1, Skip replication as replicate=0",
      "scsi",
      (o) => {
        o.ro = true;
        o.noReplicate = true;
        o.aio = "native";
      },
      `${STORED},aio=native,ro=1,replicate=0`,
    ],
    [
      "a flag the bus does not take is not written",
      "sata",
      (o) => {
        o.ro = true;
        o.iothread = true;
      },
      STORED,
    ],
  ])("%s", (_name, bus, edit, want) => {
    const opts = parseDriveOptions(STORED);
    edit(opts);
    expect(buildDriveOptions(opts, STORED, bus)).toBe(want);
  });
});

// HDEdit.js starts a new disk with Backup on and IO thread on for VirtIO
// Block, or SCSI on virtio-scsi-single: only what differs is written.
describe("newDriveOptions", () => {
  it.each([
    ["virtio", "lsi", "store01:32,iothread=1"],
    ["scsi", "virtio-scsi-single", "store01:32,iothread=1"],
    ["scsi", "lsi", "store01:32"],
    ["ide", "virtio-scsi-single", "store01:32"],
  ])("a %s disk on %s is %s", (bus, scsihw, want) => {
    expect(
      buildDriveOptions(newDriveOptions(bus, scsihw), "store01:32", bus),
    ).toBe(want);
  });
});

// parse_drive refuses these pairings, and Proxmox then names no field, so
// the dialogs check first (Drive.pm). The iops bursts need no limit there.
describe("driveLimitProblem", () => {
  it.each<[string, string, unknown]>([
    [
      "a burst without its limit",
      "store01:32,mbps_rd_max=100",
      {
        field: "mbps_rd_max",
        kind: "requires",
        key: "mbps_rd_max",
        other: "mbps_rd",
      },
    ],
    [
      "a kept burst length, in its old spelling, without its burst",
      "store01:32,mbps_rd=20,bps_rd_length=5",
      {
        field: "mbps_rd_max",
        kind: "requires",
        key: "bps_rd_max_length",
        other: "mbps_rd_max",
      },
    ],
    [
      "a read limit beside the total",
      "store01:32,mbps=50,mbps_rd=20",
      { field: "mbps_rd", kind: "beside", key: "mbps_rd", other: "mbps" },
    ],
    ["an iops burst alone", "store01:32,iops_rd_max=100", null],
    [
      "a burst with its limit, or one of 0",
      "store01:32,mbps_rd=20,mbps_rd_max=100,mbps_wr_max=0",
      null,
    ],
  ])("%s", (_name, drive, want) => {
    expect(driveLimitProblem(drive)).toEqual(want);
  });
});
