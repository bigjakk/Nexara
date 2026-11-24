import { describe, expect, it } from "vitest";
import { coverageNotes } from "./backup-notes";

// Failing runs are said whatever else protects the guest; no job is said only
// of a guest with no backup or a stale one, and only when the jobs were read.
describe("coverageNotes", () => {
  it.each([
    ["recent, in a job", "recent", true, 0, []],
    ["recent, runs failing", "recent", true, 2, ["coverageRunsFailed:2"]],
    ["recent, in no job (Veeam, say)", "recent", false, 0, []],
    ["stale, in no job", "stale", false, 0, ["coverageInNoJob"]],
    ["none, jobs unread", "none", null, 0, []],
    [
      "none, failing and in no job",
      "none",
      false,
      1,
      ["coverageRunsFailed:1", "coverageInNoJob"],
    ],
    ["not a target", "not_eligible", false, 3, []],
  ] as const)("%s", (_, status, inJob, failed, want) => {
    const got = coverageNotes({
      coverage_status: status,
      in_backup_job: inJob,
      failed_runs: failed,
    }).map((n) => (n.count ? `${n.key}:${String(n.count)}` : n.key));
    expect(got).toEqual(want);
  });
});
