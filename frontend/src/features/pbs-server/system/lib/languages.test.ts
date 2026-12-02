import { describe, expect, it } from "vitest";
import { LANGUAGES } from "@/features/clusters/lib/dc-options";
import { PBS_LANGUAGES } from "./languages";

describe("PBS languages", () => {
  it("offer Galician and Hungarian, which PVE's list must not", () => {
    const codes = (list: readonly (readonly [string, string])[]) =>
      list.map(([code]) => code);
    expect(codes(PBS_LANGUAGES)).toEqual(expect.arrayContaining(["gl", "hu"]));
    expect(codes(LANGUAGES)).not.toContain("gl");
    expect(codes(LANGUAGES)).not.toContain("hu");
  });
});
