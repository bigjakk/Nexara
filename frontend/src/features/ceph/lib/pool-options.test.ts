import { describe, expect, it } from "vitest";
import {
  changedPoolOptions,
  checkPoolForm,
  poolFormFromStatus,
  type PoolForm,
} from "./pool-options";

// A replicated pool's status read, with a target ratio and size set.
const WAS = poolFormFromStatus({
  name: "store01",
  id: 2,
  size: 3,
  min_size: 2,
  pg_num: 32,
  pgp_num: 32,
  crush_rule_name: "replicated_rule",
  pg_autoscale_mode: "on",
  target_size_ratio: 0.1,
  target_size: 2 * 1024 ** 3,
});

describe("changedPoolOptions", () => {
  // Proxmox's window sends every field; Nexara sends what changed, so a PG
  // count the autoscaler moved since is not set back, and an emptied target
  // goes as 0 (which clears it), as Proxmox's does.
  it.each<{
    name: string;
    now: Partial<PoolForm>;
    erasure?: boolean;
    want: object;
  }>([
    { name: "an unchanged form sends nothing", now: {}, want: {} },
    { name: "a changed PG count", now: { pgNum: "64" }, want: { pg_num: 64 } },
    {
      name: "a cleared ratio goes as 0",
      now: { targetRatio: "" },
      want: { target_size_ratio: 0 },
    },
    {
      name: "a target size goes in bytes, and a cleared one as 0",
      now: { targetSizeGiB: "1.5" },
      want: { target_size: "1610612736" },
    },
    {
      name: "a cleared target size",
      now: { targetSizeGiB: "" },
      want: { target_size: "0" },
    },
    {
      name: "a size and rule on a replicated pool",
      now: { size: "4", minSize: "2", crushRule: "hdd_rule" },
      want: { size: 4, crush_rule_name: "hdd_rule" },
    },
    {
      name: "an erasure pool never sends its size or rule",
      now: { size: "4", crushRule: "hdd_rule", minSize: "3" },
      erasure: true,
      want: { min_size: 3 },
    },
  ])("$name", ({ now, erasure = false, want }) => {
    expect(changedPoolOptions(WAS, { ...WAS, ...now }, erasure)).toEqual(want);
  });
});

describe("checkPoolForm", () => {
  it.each<{
    name: string;
    now: Partial<PoolForm>;
    erasure?: boolean;
    want: object;
  }>([
    {
      name: "a min. size above the size, which Ceph refuses",
      now: { minSize: "4" },
      want: { minSize: "Ceph refuses a min. size above the size." },
    },
    {
      name: "not on an erasure pool",
      now: { minSize: "4" },
      erasure: true,
      want: {},
    },
    {
      name: "Proxmox's Size bounds",
      now: { size: "1", minSize: "1" },
      want: { size: "Enter a whole number from 2 to 7." },
    },
  ])("$name", ({ now, erasure = false, want }) => {
    expect(checkPoolForm({ ...WAS, ...now }, erasure, WAS)).toEqual(want);
  });
});
