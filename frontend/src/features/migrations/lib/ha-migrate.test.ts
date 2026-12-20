import { describe, expect, it } from "vitest";
import { haIgnoresGuests, movesStoppedHAGuest } from "./ha-migrate";

describe("movesStoppedHAGuest", () => {
  it.each([
    ["a stopped HA guest", "stopped", "stopped", true],
    ["a stopped guest HA would start", "stopped", "started", true],
    ["a running HA guest migrates live", "running", "started", false],
    ["a guest HA ignores is migrated directly", "stopped", "ignored", false],
    ["a guest HA does not manage", "stopped", "", false],
  ] as const)("%s", (_name, status, haState, want) => {
    expect(movesStoppedHAGuest(status, haState)).toBe(want);
  });
});

describe("haIgnoresGuests", () => {
  const fencing = (state: string, mode?: string) => ({
    id: "fencing",
    type: "fencing",
    status: state,
    "armed-state": state,
    ...(mode === undefined ? {} : { resource_mode: mode }),
  });
  it.each([
    ["disarmed in ignore mode", [fencing("disarmed", "ignore")], true],
    ["disarming in ignore mode", [fencing("disarming", "ignore")], true],
    ["disarmed in freeze mode", [fencing("disarmed", "freeze")], false],
    ["armed", [fencing("armed")], false],
    ["a status not read", undefined, false],
  ] as const)("%s", (_name, status, want) => {
    expect(haIgnoresGuests(status)).toBe(want);
  });
});
