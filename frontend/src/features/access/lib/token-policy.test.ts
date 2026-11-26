import { describe, expect, it } from "vitest";

import {
  latestExpire,
  type TokenPolicy,
  type TokenPolicyRules,
  tokenPolicyRules,
} from "./token-policy";

// Each of the datacenter token policy's six keys, as Proxmox's token dialog
// applies it (TokenEdit.js): noon, so no midnight sits in a two-day maximum's way.
const NOW = new Date(2026, 5, 15, 12).getTime() / 1000;
const NONE: TokenPolicy = {
  "require-expiry": false,
  "max-lifetime": 0,
  "default-to-max-lifetime": false,
  "disallow-expiry-extension": false,
  "allow-extension-on-regenerate": false,
  "require-privilege-separation": false,
};
const EXPIRING = { expire: NOW + 3600, privsep: true };

describe("tokenPolicyRules", () => {
  it.each<
    [
      string,
      Partial<TokenPolicy>,
      { expire: number; privsep: boolean } | null,
      Partial<TokenPolicyRules>,
      {
        latest?: [regenerating: boolean, latest: number | undefined];
        now?: number;
      }?,
    ]
  >([
    [
      "require-expiry",
      { "require-expiry": true },
      null,
      { expiryRequired: true, maxExpire: undefined, useLifetimeField: false },
    ],
    [
      "max-lifetime of two days caps at it and prefills its day",
      { "max-lifetime": 172_800 },
      null,
      {
        expiryRequired: true,
        maxExpire: NOW + 172_800,
        defaultDay: "2026-06-17",
        defaultLifetime: 172_200,
        useLifetimeField: false,
      },
    ],
    [
      "max-lifetime of a day prefills tomorrow at five past midnight",
      { "max-lifetime": 86_400 },
      null,
      { defaultDay: "2026-06-16", useLifetimeField: false },
      { now: new Date(2026, 5, 15, 0, 5).getTime() / 1000 },
    ],
    [
      "max-lifetime under a day takes seconds",
      { "max-lifetime": 3600 },
      null,
      { useLifetimeField: true, defaultLifetime: 3000, defaultDay: "" },
    ],
    [
      "default-to-max-lifetime lets the API fill it in",
      { "max-lifetime": 172_800, "default-to-max-lifetime": true },
      null,
      { apiFillsExpiry: true },
    ],
    [
      "default-to-max-lifetime without max-lifetime does nothing",
      { "default-to-max-lifetime": true },
      null,
      { apiFillsExpiry: false, expiryRequired: false },
    ],
    [
      "disallow-expiry-extension caps an Edit at the stored expiry",
      { "disallow-expiry-extension": true },
      EXPIRING,
      { noExtension: true, regenerateExtends: false },
      { latest: [false, EXPIRING.expire] },
    ],
    [
      "allow-extension-on-regenerate lifts that cap with Regenerate",
      {
        "disallow-expiry-extension": true,
        "allow-extension-on-regenerate": true,
      },
      EXPIRING,
      { noExtension: true, regenerateExtends: true },
      { latest: [true, undefined] },
    ],
    [
      "require-privilege-separation locks it on Add",
      { "require-privilege-separation": true },
      null,
      { privsepLocked: true },
    ],
    [
      "require-privilege-separation leaves an unseparated token's Edit free",
      { "require-privilege-separation": true },
      { expire: 0, privsep: false },
      { privsepLocked: false },
    ],
  ])("%s", (_name, policy, stored, want, extra) => {
    const rules = tokenPolicyRules(
      { ...NONE, ...policy },
      extra?.now ?? NOW,
      stored,
    );
    expect(rules).toMatchObject(want);
    if (extra?.latest) {
      const [regenerating, latest] = extra.latest;
      expect(latestExpire(rules, stored?.expire ?? 0, regenerating)).toBe(
        latest,
      );
    }
  });
});
