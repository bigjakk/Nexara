import { describe, expect, it } from "vitest";

import { accountWrite, nodeACMEDomains, removeDomainWrite } from "./node-acme";

describe("removeDomainWrite", () => {
  // A slot is deleted; a domain of `acme` is cut from its list, and `acme`
  // goes once it holds nothing (Proxmox's node ACME view).
  it.each([
    [
      "the first of two",
      "account=a,domains=x;y",
      "x",
      { acme: "account=a,domains=y" },
    ],
    [
      "the last one beside an account",
      "account=a,domains=x",
      "x",
      { acme: "account=a" },
    ],
    ["the last one, with no account", "domains=x", "x", { delete: ["acme"] }],
    ["a domain listed twice", "domains=x;y;y", "x", { acme: "domains=y" }],
    ["from a setting it cannot read", "domains", "x", null],
  ])("%s", (_, acme, domain, want) => {
    const row = {
      domain,
      plugin: "",
      alias: "",
      configKey: "acme",
      type: "HTTP",
    } as const;
    expect(removeDomainWrite({ acme }, row)).toEqual(want);
  });

  it("deletes a slot", () => {
    const [row] = nodeACMEDomains({ acmedomain3: "domain=x" });
    expect(row && removeDomainWrite({}, row)).toEqual({
      delete: ["acmedomain3"],
    });
  });
});

describe("accountWrite", () => {
  it.each([
    [
      "keeps the domains",
      "account=a,domains=x;y",
      { acme: "account=b,domains=x;y" },
    ],
    ["sets one where none is", undefined, { acme: "account=b" }],
  ])("%s", (_, acme, want) => {
    expect(accountWrite(acme === undefined ? {} : { acme }, "b")).toEqual(want);
  });
});

describe("nodeACMEDomains", () => {
  it("lists both sources, with each one's challenge", () => {
    expect(
      nodeACMEDomains(
        {
          acme: "account=a,domains=pve-01.example.com",
          acmedomain0:
            "domain=www.example.com,plugin=dns01,alias=acme.example.com",
          acmedomain1: "api.example.com",
        },
        [{ plugin: "dns01", type: "dns" }],
      ).map((d) => [d.domain, d.type, d.configKey, d.plugin, d.alias]),
    ).toEqual([
      ["pve-01.example.com", "HTTP", "acme", "", ""],
      ["www.example.com", "DNS", "acmedomain0", "dns01", "acme.example.com"],
      ["api.example.com", "HTTP", "acmedomain1", "", ""],
    ]);
  });

  // PBS has five slots: a sixth key in the config is not one of its domains.
  it("reads only the slots it is given", () => {
    expect(
      nodeACMEDomains(
        {
          acmedomain0: "domain=a.example.com",
          acmedomain5: "domain=b.example.com",
        },
        [],
        [
          "acmedomain0",
          "acmedomain1",
          "acmedomain2",
          "acmedomain3",
          "acmedomain4",
        ],
      ).map((d) => d.domain),
    ).toEqual(["a.example.com"]);
  });
});
