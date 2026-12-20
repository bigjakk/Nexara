import { describe, expect, it } from "vitest";
import { isSettled, offeredActions, type PowerAction } from "./power";
import { readOnlyReason, stateOf } from "./machine-state";

const ALL = [
  "control.start",
  "control.stop",
  "control.restart",
  "control.console",
];

const offered = (
  state: string,
  kind: "vm" | "container" = "vm",
  permissions: string[] = ALL,
  readOnly = false,
) =>
  offeredActions({ state, kind, permissions }, readOnly).map((d) => d.action);

describe("offeredActions", () => {
  it.each<[string, "vm" | "container", string[], PowerAction[]]>([
    ["stopped", "vm", ALL, ["start"]],
    ["paused", "vm", ALL, ["start", "forceOff"]],
    ["running", "vm", ALL, ["shutdown", "forceOff", "restart", "reset"]],
    // Reset is a VM's only.
    ["running", "container", ALL, ["shutdown", "forceOff", "restart"]],
    // A suspended container is off, its checkpoint on disk: Start resumes it,
    // and Start afresh boots it for when that fails.
    ["suspended", "container", ALL, ["start", "startFresh"]],
    // Only what the person holds.
    ["running", "vm", ["control.restart"], ["restart", "reset"]],
    ["stopped", "vm", ["control.stop"], []],
    ["unavailable", "vm", ALL, []],
  ])("%s %s with %j offers %j", (state, kind, perms, want) => {
    expect(offered(state, kind, perms)).toEqual(want);
  });

  it("offers nothing while the machine is read-only", () => {
    expect(offered("running", "vm", ALL, true)).toEqual([]);
  });
});

describe("isSettled", () => {
  const before = { state: "running", uptime: 500 };
  it.each<[PowerAction, string, number | undefined, boolean, boolean]>([
    ["start", "running", 5, false, true],
    ["startFresh", "running", 5, false, true],
    ["start", "stopped", undefined, false, false],
    ["shutdown", "stopped", undefined, false, true],
    ["forceOff", "running", 600, false, false],
    // A restart keeps "running": the uptime going back, or a seen stop, shows it.
    ["restart", "running", 600, false, false],
    ["restart", "running", 20, false, true],
    // A reset keeps the process and its uptime: done on the 202.
    ["reset", "running", 600, false, true],
    ["restart", "stopped", undefined, true, false],
  ])("%s, now %s uptime %s, sawDown %s: %s", (a, state, up, saw, want) => {
    expect(
      isSettled(
        a,
        before,
        up === undefined ? { state } : { state, uptime_seconds: up },
        saw,
      ),
    ).toBe(want);
  });
});

describe("machine state", () => {
  it.each([
    ["running", false, "running"],
    ["stopped", false, "stopped"],
    ["review", false, "review"],
    ["unavailable", false, "unavailable"],
    ["something-new", false, "unknown"],
    // Suspended by the provider wins over the guest's own state.
    ["running", true, "providerSuspended"],
  ])("%s (suspended %s) reads %s", (state, suspended, key) => {
    expect(stateOf({ state, suspended }).key).toBe(key);
  });

  it.each([
    [{ available: true, state: "running", suspended: true }, "suspended"],
    [{ available: false, state: "review", suspended: false }, "review"],
    [
      { available: false, state: "unavailable", suspended: false },
      "unavailable",
    ],
    [{ available: true, state: "running", suspended: false }, null],
  ])("%j is read-only because %s", (m, reason) => {
    expect(readOnlyReason(m)).toBe(reason);
  });
});
