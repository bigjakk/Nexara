import { expect, it } from "vitest";
import { PBS_FEATURES, pbsOffers } from "./pbs-version";

// A field is offered from its floor's patch level on, and while the version is
// not known, since PBS itself refuses a key it does not know.
it.each([
  ["4.0.20", PBS_FEATURES.VERIFY_JOB_THREADS, true],
  ["4.0.19", PBS_FEATURES.VERIFY_JOB_THREADS, false],
  ["4.1.6", PBS_FEATURES.VERIFY_JOB_THREADS, true],
  ["2.1.6", PBS_FEATURES.NAMESPACES, false],
  ["", PBS_FEATURES.MOVE, true],
])("pbsOffers(%j, %j) is %s", (version, floor, want) => {
  expect(pbsOffers(version, floor)).toBe(want);
});
