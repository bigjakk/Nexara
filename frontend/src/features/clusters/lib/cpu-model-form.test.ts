import { describe, expect, it } from "vitest";
import {
  type CustomCPUModel,
  buildModelFlags,
  checkModelValues,
  modelCreateBody,
  modelUpdateBody,
  modelValuesOf,
  newModelValues,
  parseModelFlags,
} from "./cpu-model-form";

const MODEL: CustomCPUModel = {
  cputype: "custom-model01",
  "reported-model": "EPYC",
  hidden: true,
  "hv-vendor-id": "example01",
  flags: "+aes;-md-clear",
  "phys-bits": "host",
  level: 30,
  digest: "d1",
};

describe("custom CPU model form", () => {
  it("round-trips a model's flags in a stable order", () => {
    expect(buildModelFlags(parseModelFlags("-md-clear;+aes"))).toBe(
      "+aes;-md-clear",
    );
  });

  it.each([
    ["a name with a prefix", { name: "custom-model01" }, undefined],
    [
      "a 40-character name with a prefix",
      { name: "custom-" + "a".repeat(40) },
      undefined,
    ],
    ["a one-letter name", { name: "a" }, "name"],
    ["a name starting with a digit", { name: "1ab" }, "name"],
    ["a vendor id over 12", { hvVendorId: "abcdefghijklm" }, "hvVendorId"],
    ["phys-bits 7", { physBits: "7" }, "physBits"],
    ["phys-bits host", { physBits: "host" }, undefined],
    ["no base model", { reportedModel: "" }, "reportedModel"],
  ] as const)("checks %s", (_label, patch, bad) => {
    const v = {
      ...newModelValues(),
      name: "model01",
      reportedModel: "EPYC",
      ...patch,
    };
    expect(Object.keys(checkModelValues(v, true))).toEqual(bad ? [bad] : []);
  });

  it("creates with only what is set", () => {
    expect(
      modelCreateBody({
        ...newModelValues(),
        name: " model01 ",
        reportedModel: "EPYC",
        flags: { aes: "on" },
      }),
    ).toEqual({ cputype: "model01", "reported-model": "EPYC", flags: "+aes" });
  });

  // The update names removals in delete, never also sends them, and pins the digest.
  it("updates only what moved, clearing through delete", () => {
    const v = {
      ...modelValuesOf(MODEL),
      hidden: false,
      hvVendorId: "",
      reportedModel: "Haswell",
    };
    expect(modelUpdateBody(MODEL, v)).toEqual({
      "reported-model": "Haswell",
      delete: ["hv-vendor-id", "hidden"],
      digest: "d1",
    });
    expect(modelUpdateBody(MODEL, modelValuesOf(MODEL))).toBeNull();
  });
});
