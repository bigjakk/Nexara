import { describe, expect, it } from "vitest";
import { PVE_FEATURES } from "@/lib/pve-version";
import {
  consentTextOf,
  consentTextValue,
  datacenterOptionOffered,
  locationValue,
  networkSuggestions,
  signInBreakage,
  tokenPolicyFieldsOf,
  tokenPolicyValue,
  withTokenPolicyField,
} from "./dc-options";

describe("networkSuggestions", () => {
  // One per network, IPv6 as well (Proxmox's selector offers cidr6 too).
  it.each([
    [
      "IPv4 and IPv6 interfaces of two nodes",
      [
        { cidr: "192.0.2.11/24", cidr6: "2001:db8::11/64" },
        { cidr: "192.0.2.12/24", cidr6: "2001:DB8:0:0:0:0:0:12/64" },
      ],
      ["192.0.2.0/24", "2001:db8::/64"],
    ],
    [
      "a prefix inside a group, and the longest zero run compressed",
      [{ cidr6: "2001:db8:0:1234::5/56" }],
      ["2001:db8:0:1200::/56"],
    ],
    ["an address that is not one", [{ cidr6: "2001:db8::1::2/64" }], []],
  ])("%s", (_name, interfaces, want) => {
    expect(networkSuggestions([{ interfaces }])).toEqual(want);
  });
});

// The token policy's gate (9.2.31): a release that may have it still needs
// every node known at the patch, and a node not known is not known older.
describe("datacenterOptionOffered", () => {
  const floor = PVE_FEATURES.DC_TOKEN_POLICY;
  const node = (v: string) => `pve-manager/${v}/0123abcd`;
  it.each([
    [
      "every node at the floor",
      "9.2",
      undefined,
      [node("9.2.31"), node("9.3.1")],
      true,
    ],
    [
      "a node below it",
      "9.2",
      undefined,
      [node("9.3.1"), node("9.2.30")],
      false,
    ],
    [
      "a node whose version is not known",
      "9.2",
      undefined,
      [node("9.2.31"), ""],
      true,
    ],
    ["a release below the floor's", "9.1", undefined, [node("9.2.31")], false],
    ["a release not known", "", undefined, [node("9.2.30")], true],
    ["a policy already set", "9.1", { "max-expire": "30d" }, [], true],
  ])("%s", (_name, release, stored, nodes, want) => {
    expect(datacenterOptionOffered(release, floor, stored, nodes)).toBe(want);
  });
});

describe("tokenPolicyValue", () => {
  const none = tokenPolicyFieldsOf(undefined);
  // Nexara's read gives each value as text. The order is Proxmox's editor's.
  it.each([
    [
      "a 30-day maximum implies an expiry",
      undefined,
      { ...none, "max-lifetime": "30" },
      "require-expiry=1,max-lifetime=2592000",
    ],
    [
      "an untouched maximum is kept to the second",
      { "max-lifetime": "86401" },
      withTokenPolicyField(
        tokenPolicyFieldsOf({ "max-lifetime": "86401" }),
        "require-privilege-separation",
        true,
      ),
      "require-expiry=1,require-privilege-separation=1,max-lifetime=86401",
    ],
    [
      "everything cleared deletes the policy",
      { "require-expiry": "1", "max-lifetime": "86400" },
      none,
      "",
    ],
    [
      "Allow Extension goes once Disallow is cleared",
      {
        "disallow-expiry-extension": "1",
        "allow-extension-on-regenerate": "1",
        "require-privilege-separation": "1",
      },
      withTokenPolicyField(
        tokenPolicyFieldsOf({
          "disallow-expiry-extension": "1",
          "allow-extension-on-regenerate": "1",
          "require-privilege-separation": "1",
        }),
        "disallow-expiry-extension",
        false,
      ),
      "require-privilege-separation=1",
    ],
  ])("%s", (_name, stored, fields, want) => {
    expect(tokenPolicyValue(fields, stored)).toEqual({ ok: true, value: want });
  });
});

describe("the consent text and the location", () => {
  // Proxmox stores base64 of UTF-8 and shows it decoded (ObjectGrid.js).
  it("a consent text with a non-ASCII letter round-trips through base64", () => {
    const value = consentTextValue("Nur für Befugte.");
    expect(value).toBe("TnVyIGbDvHIgQmVmdWd0ZS4=");
    expect(consentTextOf(value)).toBe("Nur für Befugte.");
  });

  it.each([
    [
      "coordinates and a name",
      { latitude: "12.5", longitude: "-45.25", name: "Site A" },
      undefined,
      "latitude=12.5,longitude=-45.25,name=Site A",
    ],
    [
      "all empty deletes it",
      { latitude: "", longitude: "", name: "" },
      "latitude=12.5,longitude=-45.25",
      "",
    ],
  ])("location: %s", (_name, fields, stored, want) => {
    expect(locationValue(fields, stored)).toEqual({ ok: true, value: want });
  });
});

describe("signInBreakage", () => {
  const id = { id: "pve.example.com", rp: "pve.example.com" };
  const edited = { rp: "pve.example.com", origin: "", id: "pve.example.com" };
  const none = { rp: "", origin: "", id: "" };
  const noU2F = { appid: "", origin: "" };
  // Nexara's read. Proxmox accepts each and fails only at sign-in.
  it.each([
    [
      "a changed WebAuthn ID",
      { webauthn: id },
      { ...edited, id: "example.com" },
      noU2F,
      ["WebAuthn"],
    ],
    [
      "WebAuthn removed",
      {
        webauthn: { rp: "pve.example.com", origin: "https://pve.example.com" },
      },
      none,
      noU2F,
      ["WebAuthn"],
    ],
    [
      "only the WebAuthn origin changed",
      { webauthn: id },
      { ...edited, origin: "https://pve.example.com" },
      noU2F,
      [],
    ],
    [
      "a changed U2F AppID",
      { u2f: { appid: "https://pve.example.com" } },
      none,
      { appid: "https://example.com", origin: "" },
      ["U2F"],
    ],
    [
      "U2F removed",
      { u2f: { origin: "https://pve.example.com" } },
      none,
      noU2F,
      ["U2F"],
    ],
  ])("%s", (_name, stored, webauthn, u2f, want) => {
    expect(signInBreakage(stored, u2f, webauthn)).toEqual(want);
  });
});
