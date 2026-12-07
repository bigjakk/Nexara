import { describe, expect, it } from "vitest";
import type { StoragePlugin } from "../types/storage";
import { pluginContent, pluginFields } from "./plugin-fields";

// A third-party plugin as GET .../plugins/storage?origin=custom answers.
const PLUGIN: StoragePlugin = {
  type: "custom01",
  origin: "custom",
  display_name: "Custom 01",
  content: { supported: ["images", "iso", "none"], default: ["images"] },
  schema: {
    endpoint: {
      type: "string",
      optional: false,
      fixed: true,
      sensitive: false,
      advanced: false,
      hidden: false,
    },
    apisecret: {
      type: "string",
      optional: false,
      fixed: false,
      sensitive: true,
      advanced: false,
      hidden: false,
    },
    timeout: {
      type: "integer",
      optional: true,
      fixed: false,
      sensitive: false,
      advanced: true,
      hidden: false,
      default: "120",
      minimum: 1,
    },
    thin: {
      type: "boolean",
      optional: true,
      fixed: false,
      sensitive: false,
      advanced: false,
      hidden: false,
      default: "0",
      title: "Thin provisioning",
    },
    pin: {
      type: "integer",
      optional: true,
      fixed: false,
      sensitive: true,
      advanced: false,
      hidden: false,
      default: "1234",
    },
    constructor: {
      type: "string",
      optional: true,
      fixed: false,
      sensitive: false,
      advanced: false,
      hidden: false,
    },
    mode: {
      type: "string",
      optional: true,
      fixed: false,
      sensitive: false,
      advanced: false,
      hidden: false,
      enum: ["a", "b"],
    },
    internal: {
      type: "string",
      optional: true,
      fixed: false,
      sensitive: false,
      advanced: false,
      hidden: true,
    },
    nodes: {
      type: "string",
      optional: true,
      fixed: false,
      sensitive: false,
      advanced: false,
      hidden: false,
    },
    content: {
      type: "string",
      optional: true,
      fixed: false,
      sensitive: false,
      advanced: false,
      hidden: false,
    },
  },
};

describe("pluginFields", () => {
  it("draws each setting its schema's way, sorted, without the ones the dialog owns", () => {
    const fields = pluginFields(PLUGIN);
    expect(fields.map((f) => f.key)).toEqual([
      "apisecret",
      "endpoint",
      "mode",
      "pin",
      "thin",
      "timeout",
    ]);
    const by = Object.fromEntries(fields.map((f) => [f.key, f]));
    // A sensitive setting is a password input; a fixed one is set at creation only.
    expect(by["apisecret"]).toMatchObject({ type: "password", required: true });
    expect(by["endpoint"]).toMatchObject({
      type: "text",
      fixed: true,
      label: "Endpoint",
    });
    // Sensitive whatever its type: a password input, and no default shown.
    expect(by["pin"]).toMatchObject({ type: "password" });
    expect(by["pin"]).not.toHaveProperty("placeholder");
    expect(by["timeout"]).toMatchObject({ type: "number", placeholder: "120" });
    // A box left at the schema's default is not sent.
    expect(by["thin"]).toMatchObject({
      type: "checkbox",
      deleteEmpty: true,
      label: "Thin provisioning",
    });
    expect(by["mode"]?.options?.map((o) => o.value)).toEqual(["", "a", "b"]);
  });

  it("names the content types the dialog knows, and the defaults", () => {
    expect(pluginContent(PLUGIN)).toEqual({
      available: ["images", "iso"],
      defaults: ["images"],
    });
  });
});
