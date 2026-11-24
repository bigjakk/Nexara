import { describe, expect, it } from "vitest";
import { storagePlaces } from "./backup-places";

describe("storagePlaces", () => {
  it.each([
    [[], ""],
    [
      [
        { storage: "local", node: "pve-02" },
        { storage: "store01", node: "" },
        { storage: "local", node: "pve-01" },
      ],
      "local (pve-01, pve-02), store01",
    ],
  ])("%j reads %j", (listings, want) => {
    expect(storagePlaces(listings)).toBe(want);
  });
});
