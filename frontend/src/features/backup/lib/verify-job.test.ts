import { describe, expect, it } from "vitest";
import type { PBSVerifyJobConfig } from "../types/pbs-jobs";
import {
  formatRunDuration,
  newVerifyJobDraft,
  verifyJobChange,
  verifyJobCreateBody,
  verifyJobDraft,
  type VerifyJobDraft,
} from "./verify-job";

const opened: PBSVerifyJobConfig = {
  id: "v-0000000a-0001",
  store: "datastore01",
  ns: "ns01",
  "max-depth": 0,
  "ignore-verified": true,
  "outdated-after": 30,
  schedule: "daily",
  comment: "weekly check",
  "read-threads": 2,
};

// An edit sends what moved from the job it opened with and clears what was
// emptied, as PBS's editor deletes an emptied field; Re-verify after is off,
// and sends nothing, without Skip verified.
describe("verifyJobChange", () => {
  it.each<[string, Partial<VerifyJobDraft>, object]>([
    ["nothing moved", {}, {}],
    ["the comment", { comment: "nightly check" }, { comment: "nightly check" }],
    [
      "emptied fields",
      { maxDepth: "", comment: " ", readThreads: "" },
      { delete: ["max-depth", "comment", "read-threads"] },
    ],
    ["the root namespace", { ns: "" }, { delete: ["ns"] }],
    ["no schedule", { scheduled: false }, { delete: ["schedule"] }],
    [
      "Skip verified off",
      { ignoreVerified: false, outdatedAfter: "" },
      { "ignore-verified": false },
    ],
    [
      "Re-verify after emptied",
      { outdatedAfter: "" },
      { delete: ["outdated-after"] },
    ],
  ])("%s", (_, edit, want) => {
    expect(
      verifyJobChange(opened, { ...verifyJobDraft(opened), ...edit }),
    ).toEqual(want);
  });
});

// A new job sends PBS's Add defaults, its id only when one was typed, and no
// root namespace.
describe("verifyJobCreateBody", () => {
  it.each<[string, Partial<VerifyJobDraft>, object]>([
    [
      "PBS's defaults",
      {},
      {
        store: "datastore01",
        "ignore-verified": true,
        schedule: "daily",
        "outdated-after": 30,
      },
    ],
    [
      "every option",
      {
        jobId: "v-0000000a-0002",
        ns: "ns01/ns02",
        maxDepth: "1",
        scheduled: false,
        ignoreVerified: false,
        readThreads: "2",
        verifyThreads: "8",
      },
      {
        store: "datastore01",
        job_id: "v-0000000a-0002",
        ns: "ns01/ns02",
        "max-depth": 1,
        "ignore-verified": false,
        "read-threads": 2,
        "verify-threads": 8,
      },
    ],
  ])("%s", (_, edit, want) => {
    expect(
      verifyJobCreateBody({ ...newVerifyJobDraft("datastore01"), ...edit }),
    ).toEqual(want);
  });
});

// PBS's own wording of a run's length (format_duration_human).
it.each([
  [0.05, "<0.1s"],
  [65.5, "1m 5.5s"],
  [3725, "1h 2m 5s"],
  [90061, "1d 1h 1m"],
])("formatRunDuration(%s) is %s", (seconds, want) => {
  expect(formatRunDuration(seconds)).toBe(want);
});
