import { describe, expect, it } from "vitest";

import { recoveryProgress } from "./ceph-health";
import type { CephPGMap } from "../types/ceph";

const pgmap = (recovery: Partial<CephPGMap>): CephPGMap => ({
  bytes_used: 0,
  bytes_avail: 0,
  bytes_total: 0,
  read_bytes_sec: 0,
  write_bytes_sec: 0,
  read_op_per_sec: 0,
  write_op_per_sec: 0,
  num_pgs: 97,
  ...recovery,
});

// Proxmox's ceph/Status.js: the misplaced total before the unfound and the
// degraded one, every unhealthy object counted against it, and the time left
// at 4 MiB an object; nothing shown without a total.
describe("recoveryProgress", () => {
  it.each([
    { name: "nothing to recover", recovery: {}, want: null },
    {
      name: "degraded, no speed",
      recovery: { degraded_objects: 10, degraded_total: 100 },
      want: { percent: 90, bytesPerSec: 0, secondsLeft: undefined },
    },
    {
      name: "misplaced and degraded, at 4 MiB/s",
      recovery: {
        misplaced_objects: 50,
        misplaced_total: 1000,
        degraded_objects: 10,
        degraded_total: 3000,
        recovering_bytes_per_sec: 4 * 1024 * 1024,
        recovering_objects_per_sec: 1,
      },
      want: { percent: 94, bytesPerSec: 4194304, secondsLeft: 60 },
    },
    {
      name: "a rate with no total",
      recovery: { recovering_objects_per_sec: 3 },
      want: null,
    },
  ])("$name", ({ recovery, want }) => {
    expect(recoveryProgress(pgmap(recovery))).toEqual(want);
  });
});
