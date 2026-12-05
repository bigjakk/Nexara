import { describe, expect, it } from "vitest";
import type { PBSS3Endpoint, PBSS3Save } from "./pbs-s3-queries";
import {
  buildS3Save,
  s3FormValues,
  s3NeedsKeys,
  type S3FormValues,
  type S3Offers,
} from "./s3-endpoint-form";

const ALL: S3Offers = {
  quirks: true,
  rateLimits: true,
  requestLimits: true,
  nodeProxy: true,
};

const OPEN: PBSS3Endpoint = {
  id: "endpoint01",
  endpoint: "s3.example.com",
  port: 9000,
  region: "region-01",
  "path-style": true,
  "provider-quirks": ["skip-if-none-match-header"],
  "rate-in": "10 MiB",
  "access-key-set": true,
  "secret-key-set": true,
  save_token: "v1.token01",
};

describe("buildS3Save", () => {
  it.each<[string, PBSS3Endpoint | null, Partial<S3FormValues>, PBSS3Save]>([
    [
      "a new endpoint sends what is filled in, the scheme dropped",
      null,
      {
        endpoint: "https://s3.example.com",
        accessKey: "key01",
        secretKey: "secret01",
        port: "9000",
        pathStyle: true,
      },
      {
        endpoint_id: "endpoint01",
        endpoint: "s3.example.com",
        "access-key": "key01",
        "secret-key": "secret01",
        port: 9000,
        "path-style": true,
      },
    ],
    [
      "an untouched edit sends only the save token, and no key",
      OPEN,
      {},
      { endpoint_id: "endpoint01", save_token: "v1.token01" },
    ],
    [
      "an emptied field and an unticked box are cleared",
      OPEN,
      { region: "", pathStyle: false, rateIn: "", quirks: [] },
      {
        endpoint_id: "endpoint01",
        save_token: "v1.token01",
        delete: ["region", "path-style", "provider-quirks", "rate-in"],
      },
    ],
    [
      "a typed key is sent, a changed value replaces",
      OPEN,
      { secretKey: "secret02", port: "9443" },
      {
        endpoint_id: "endpoint01",
        save_token: "v1.token01",
        "secret-key": "secret02",
        port: 9443,
      },
    ],
  ])("%s", (_name, original, change, want) => {
    const values = { ...s3FormValues(original), ...change };
    expect(buildS3Save(values, "endpoint01", original, ALL)).toEqual(want);
  });

  // A server without the field does not get it, whatever the form holds.
  it("leaves out a field the server's version does not have", () => {
    const values = {
      ...s3FormValues(OPEN),
      rateIn: "",
      useNodeProxy: true,
      limitActive: "5",
    };
    const none: S3Offers = {
      quirks: false,
      rateLimits: false,
      requestLimits: false,
      nodeProxy: false,
    };
    expect(buildS3Save(values, "endpoint01", OPEN, none)).toEqual({
      endpoint_id: "endpoint01",
      save_token: "v1.token01",
    });
  });
});

describe("s3NeedsKeys", () => {
  it.each([
    [
      "an address change",
      { endpoint_id: "e", endpoint: "s3.example.net" },
      true,
    ],
    ["a cleared port", { endpoint_id: "e", delete: ["port"] }, true],
    ["a changed fingerprint", { endpoint_id: "e", fingerprint: "AA" }, true],
    [
      "the secret key alone",
      { endpoint_id: "e", endpoint: "x", "secret-key": "k" },
      true,
    ],
    [
      "the access key alone",
      { endpoint_id: "e", endpoint: "x", "access-key": "k" },
      true,
    ],
    [
      "both keys with it",
      { endpoint_id: "e", endpoint: "x", "access-key": "a", "secret-key": "k" },
      false,
    ],
    ["a rate limit", { endpoint_id: "e", "rate-in": "1 MiB" }, false],
  ] as [string, PBSS3Save, boolean][])("%s", (_name, save, want) => {
    expect(s3NeedsKeys(save)).toBe(want);
  });
});
