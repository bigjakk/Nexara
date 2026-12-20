import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { localDayStart } from "./local-day";

// Paris's clocks go forward on 2026-03-29, so that day lasts 23 hours wherever
// the suite runs and start + days * 86400 cannot pass. Midnights are computed
// in the bodies: the table is built before the zone is stubbed.
describe("localDayStart", () => {
  beforeEach(() => {
    vi.stubEnv("TZ", "Europe/Paris");
  });
  afterEach(() => {
    vi.unstubAllEnvs();
  });

  it("runs in a zone where 2026-03-29 lasts 23 hours", () => {
    const hours =
      (new Date(2026, 2, 30).getTime() - new Date(2026, 2, 29).getTime()) /
      3_600_000;
    expect(hours).toBe(23);
  });

  it.each([
    ["2026-03-29", 0, [2026, 2, 29]],
    ["2026-03-29", 1, [2026, 2, 30]],
    ["2026-12-31", 1, [2027, 0, 1]],
    ["", 1, undefined],
  ] as const)("%s plus %s days", (day, days, want) => {
    expect(localDayStart(day, days)).toBe(
      want === undefined
        ? undefined
        : new Date(want[0], want[1], want[2]).getTime() / 1000,
    );
  });
});
