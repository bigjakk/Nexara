import { describe, expect, it } from "vitest";
import { ldapPortMismatch } from "./ldap-port";

describe("ldapPortMismatch", () => {
  it.each([
    ["ldaps://ldap.example.com:389", "636"],
    ["ldaps://ldap.example.com:3268/", "3269"],
    ["ldap://ldap.example.com:636", "389"],
    ["ldaps://[2001:db8::1]:389", "636"],
    ["ldaps://ldap.example.com:636", undefined],
    ["ldap://ldap.example.com:389", undefined],
    ["ldaps://ldap.example.com", undefined],
    ["ldaps://ldap.example.com:10389", undefined],
    ["ldap", undefined],
    ["", undefined],
  ])("%s expects %s", (url, expected) => {
    expect(ldapPortMismatch(url)?.expected).toBe(expected);
  });
});
