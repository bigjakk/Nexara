import { expect, it } from "vitest";
import { zfsHealthTone } from "./zfs-health";

it.each([
  ["ONLINE", "ok"],
  ["AVAIL", "ok"],
  ["DEGRADED", "warn"],
  ["REMOVED", "warn"],
  ["INUSE", "warn"],
  ["UNAVAIL", "bad"],
  ["FAULTED", "bad"],
  ["OFFLINE", "bad"],
] as const)("%s reads as %s", (health, tone) => {
  expect(zfsHealthTone(health)).toBe(tone);
});
