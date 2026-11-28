import { describe, expect, it } from "vitest";
import {
  DEFAULT_LOG_RATELIMIT,
  logRatelimitProblem,
  parseLogRatelimit,
  printLogRatelimit,
  type LogRatelimit,
} from "./firewall-options";

// pve-fw-log-ratelimit: enable is the default key, so a bare "0" turns the
// limit off; what a value leaves out is Proxmox's default.
describe("parseLogRatelimit", () => {
  it.each([
    [undefined, DEFAULT_LOG_RATELIMIT],
    ["0", { ...DEFAULT_LOG_RATELIMIT, enable: false }],
    [
      "enable=1,rate=5/minute,burst=10",
      { enable: true, rate: 5, unit: "minute", burst: 10 },
    ],
    ["off,burst=0", { ...DEFAULT_LOG_RATELIMIT, enable: false, burst: 0 }],
  ])("%s", (value, want) => {
    expect(parseLogRatelimit(value)).toEqual(want);
  });
});

it("prints every key, as Proxmox's editor sends them", () => {
  expect(
    printLogRatelimit({ enable: true, rate: 5, unit: "minute", burst: 10 }),
  ).toBe("enable=1,rate=5/minute,burst=10");
});

// The API's bounds, not the editor's 1 to 99 (decision 9).
describe("logRatelimitProblem", () => {
  const limit = (patch: Partial<LogRatelimit>): LogRatelimit => ({
    ...DEFAULT_LOG_RATELIMIT,
    ...patch,
  });
  it.each([
    [limit({ rate: 500, burst: 10000 }), null],
    [limit({ burst: null }), null],
    [limit({ rate: 0 }), "rate"],
    [limit({ burst: 10001 }), "burst"],
  ])("%j → %s", (value, want) => {
    expect(logRatelimitProblem(value)).toBe(want);
  });
});
