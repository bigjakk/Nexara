import { describe, expect, it } from "vitest";
import { networkSuggestions, signInBreakage } from "./dc-options";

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
