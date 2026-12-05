import { describe, expect, it } from "vitest";
import {
  needsPluginData,
  pluginUpdateBody,
  type PluginEditValues,
} from "./plugin-edit";

const stored = { plugin: "plugin01", type: "dns", api: "cf" };
const same: PluginEditValues = {
  api: "cf",
  delay: "",
  dataFields: {},
  rawData: "",
};

describe("pluginUpdateBody", () => {
  it.each([
    ["nothing changed", {}, null],
    ["a new delay", { delay: "60" }, { "validation-delay": 60, digest: "tok" }],
    ["30 with none stored", { delay: "30" }, null],
    [
      "re-entered credentials replace the set",
      { dataFields: { CF_Token: "x", CF_Zone: "" } },
      { data: "CF_Token=x", digest: "tok" },
    ],
    [
      "KEY=VALUE lines for a provider without schema fields",
      { api: "desec", rawData: "DEDYN_TOKEN=x\nnot a pair" },
      { api: "desec", data: "DEDYN_TOKEN=x", digest: "tok" },
    ],
    [
      "a new provider with its credentials",
      { api: "route53", dataFields: { K: "v" } },
      { api: "route53", data: "K=v", digest: "tok" },
    ],
  ])("%s", (_name, patch, want) => {
    expect(pluginUpdateBody(stored, { ...same, ...patch }, "tok")).toEqual(
      want,
    );
  });

  it.each(["", "30"])("a stored delay set to %j is deleted", (delay) => {
    expect(
      pluginUpdateBody(
        { ...stored, "validation-delay": 60 },
        { ...same, delay },
        "tok",
      ),
    ).toEqual({ delete: ["validation-delay"], digest: "tok" });
  });
});

describe("needsPluginData", () => {
  it("holds a provider change until its credentials are entered", () => {
    expect(needsPluginData(stored, { ...same, api: "route53" })).toBe(true);
    expect(
      needsPluginData(stored, {
        ...same,
        api: "route53",
        dataFields: { K: "v" },
      }),
    ).toBe(false);
    expect(needsPluginData(stored, same)).toBe(false);
  });
});
