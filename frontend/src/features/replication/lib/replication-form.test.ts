import { describe, expect, it } from "vitest";
import { nextJobId } from "./replication-form";

describe("nextJobId", () => {
  it.each([
    ["none", "100", [], "100-0"],
    ["after a delete left a gap", "100", ["100-1"], "100-2"],
    ["highest plus one", "100", ["100-0", "100-3", "100-1"], "100-4"],
    ["others' ids ignored", "100", ["101-5", "1000-7"], "100-0"],
  ])("%s", (_name, guest, ids, want) => {
    expect(
      nextJobId(
        guest,
        ids.map((id) => ({ id })),
      ),
    ).toBe(want);
  });
});
