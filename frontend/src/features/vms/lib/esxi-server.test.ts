import { describe, expect, it } from "vitest";
import { splitServerPort } from "./esxi-server";

describe("splitServerPort", () => {
  it.each([
    ["esxi.example.com", { server: "esxi.example.com" }],
    ["esxi.example.com:8443", { server: "esxi.example.com", port: 8443 }],
    ["192.0.2.5:443", { server: "192.0.2.5", port: 443 }],
    ["2001:db8::5", { server: "2001:db8::5" }],
    ["[2001:db8::5]", { server: "2001:db8::5" }],
    ["[2001:db8::5]:8443", { server: "2001:db8::5", port: 8443 }],
    ["esxi.example.com:70000", { server: "esxi.example.com", invalid: true }],
  ])("%s", (input, want) => {
    expect(splitServerPort(input)).toEqual(want);
  });
});
