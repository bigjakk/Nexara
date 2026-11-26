import { describe, expect, it } from "vitest";
import type {
  PBSDatastoreMetric,
  PBSSnapshot,
  PBSVerifyJob,
} from "../types/backup";
import type { PBSGCStatus } from "../types/pbs-datastore";
import {
  capacityForecast,
  dedupFactor,
  lastGarbageCollection,
  runStateTone,
  snapshotFacts,
  verifyFacts,
} from "./datastore-facts";

const STORE = "datastore01";

describe("runStateTone", () => {
  it.each([
    ["", "idle"],
    ["OK", "ok"],
    ["ok", "ok"],
    ["WARNINGS: 2", "warn"],
    ["connection refused", "bad"],
    ["unknown", "unknown"],
  ])("%j reads as %s", (state, tone) => {
    expect(runStateTone(state)).toBe(tone);
  });
});

it("counts a datastore's own snapshots, their guests and the verified ones", () => {
  const snap = (over: Partial<PBSSnapshot> & { ns?: string }) =>
    ({
      datastore: STORE,
      backup_type: "vm",
      backup_id: "100",
      verified: true,
      ...over,
    }) as PBSSnapshot;
  expect(
    snapshotFacts(
      [
        snap({}),
        snap({ verified: false }),
        snap({ backup_type: "ct" }),
        snap({ datastore: "datastore02" }),
      ],
      STORE,
    ),
  ).toEqual({ count: 3, guests: 2, verified: 2 });
  // One guest backed up into two namespaces is two groups, as PBS lists them.
  expect(snapshotFacts([snap({}), snap({ ns: "ns01" })], STORE).guests).toBe(2);
});

describe("lastGarbageCollection", () => {
  // PBS 3.2's job status names its store, and an outcome once a run ended;
  // before 3.2 the status is the last run's figures alone.
  const UPID = `UPID:pbs01:0000ABCD:00012345:00000000:00000064:garbage_collection:${STORE}:root@pam:`;
  const figures = {
    "index-file-count": 2,
    "index-data-bytes": 4000,
    "disk-bytes": 1000,
    "disk-chunks": 4,
    "removed-bytes": 0,
    "removed-chunks": 0,
    "pending-bytes": 0,
    "pending-chunks": 0,
    "removed-bad": 0,
    "still-bad": 0,
  };
  const running: PBSGCStatus = { store: STORE, upid: UPID, ...figures };
  const ran = (state: string): PBSGCStatus => ({
    ...running,
    "last-run-state": state,
    "last-run-endtime": 160,
  });

  it.each([
    ["an OK run, when it ended", ran("OK"), { outcome: "ok", at: 160 }],
    ["a failed run", ran("disk full"), { outcome: "failed", at: 160 }],
    [
      "one running, from its task's start",
      running,
      { outcome: "running", at: 100 },
    ],
    ["none yet", { ...running, upid: null }, null],
    ["before PBS 3.2, no outcome", { upid: UPID, ...figures }, null],
  ])("%s", (_, gc, expected) => {
    expect(lastGarbageCollection(gc)).toEqual(expected);
  });

  it.each([
    ["the indexed data over the disk", ran("OK"), 4],
    ["1 for an empty disk", { ...ran("OK"), "disk-bytes": 0 }, 1],
    ["none before any run", { ...running, upid: null }, null],
  ])("deduplication factor: %s", (_, gc, expected) => {
    expect(dedupFactor(gc)).toBe(expected);
  });
});

it("reports a datastore's verify jobs by their schedules and worst last run", () => {
  const job = (over: Partial<PBSVerifyJob>) =>
    ({
      store: STORE,
      schedule: "daily",
      last_run_state: "OK",
      ...over,
    }) as PBSVerifyJob;
  expect(verifyFacts([job({ store: "datastore02" })], STORE)).toEqual({
    jobs: 0,
    schedule: "",
    tone: "idle",
  });
  expect(
    verifyFacts(
      [
        job({}),
        job({ schedule: "" }),
        job({ schedule: "sat 02:00", last_run_state: "verification failed" }),
      ],
      STORE,
    ),
  ).toEqual({ jobs: 3, schedule: "daily, sat 02:00", tone: "bad" });
  // An unknown result is not outranked by an OK one.
  expect(
    verifyFacts(
      [job({ last_run_state: "OK" }), job({ last_run_state: "unknown" })],
      STORE,
    ).tone,
  ).toBe("unknown");
});

describe("capacityForecast", () => {
  const DAY = 86_400_000;
  const T0 = Date.parse("2026-09-01T00:00:00Z");
  const samples = (used: number[], total = 1_000): PBSDatastoreMetric[] =>
    used.map((u, i) => ({
      time: new Date(T0 + i * DAY).toISOString(),
      pbs_server_id: "pbs-1",
      datastore: STORE,
      total,
      used: u,
      avail: total - u,
    }));

  it("needs three samples before it draws anything", () => {
    expect(capacityForecast(samples([10, 20]), STORE).points).toEqual([]);
  });

  it("projects a growing datastore to the step at which it fills", () => {
    // 100 a day from 100 reaches 1010 a little after nine days, which the
    // six-hour steps first see at nine and a quarter.
    const forecast = capacityForecast(samples([100, 200, 300], 1_010), STORE);
    expect(forecast.totalCapacity).toBe(1_010);
    expect(forecast.fullDate?.getTime()).toBe(T0 + 9.25 * DAY);
    expect(forecast.points.at(-1)?.forecast).toBe(1_010);
  });

  it("projects nothing for a datastore that is not growing", () => {
    const forecast = capacityForecast(samples([300, 300, 290]), STORE);
    expect(forecast.fullDate).toBeNull();
    expect(forecast.points).toHaveLength(3);
  });
});
