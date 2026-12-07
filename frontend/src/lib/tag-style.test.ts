import { describe, expect, it } from "vitest";
import { styleTags, tagsOutsideAllowed } from "./tag-style";

// Expected values come from running Proxmox's own stringToRGB / getTextContrastClass.
describe("styleTags", () => {
  it.each([
    [
      "Proxmox's colour and contrast for a name",
      "hztag01;hztag02",
      {},
      [
        ["hztag01", "rgb(112.9, 152.10000000000002, 198.3)", "#fff"],
        ["hztag02", "rgb(203.2, 168.2, 208.10000000000002)", "#000"],
      ],
    ],
    [
      "an override without a text colour picks the contrast",
      "hztag01",
      { colorMap: "hztag01:204080" },
      [["hztag01", "rgb(32, 64, 128)", "#fff"]],
    ],
    [
      "an override with a text colour keeps it",
      "hztag01",
      { colorMap: "hztag01:204080:ff0000" },
      [["hztag01", "rgb(32, 64, 128)", "rgb(255, 0, 0)"]],
    ],
    [
      "sorted case-insensitively unless ordering is config",
      "b,A;a c",
      {},
      [["a"], ["A"], ["b"], ["c"]],
    ],
    [
      "config ordering keeps the guest's order",
      "b,A;a c",
      { ordering: "config" },
      [["b"], ["A"], ["a"], ["c"]],
    ],
  ])("%s", (_name, tags, style, expected) => {
    const got = styleTags(tags, style).map((t) =>
      expected[0]?.length === 1 ? [t.tag] : [t.tag, t.background, t.color],
    );
    expect(got).toEqual(expected);
  });
});

describe("tagsOutsideAllowed", () => {
  it.each<
    [string, string, string, string[] | undefined, string, string[], string[]]
  >([
    ["free allows any tag", "x;y", "x", ["y"], "free", [], []],
    [
      "a list refuses a new tag outside it",
      "x;y",
      "x",
      ["z"],
      "list",
      ["y"],
      [],
    ],
    ["a tag the guest already has is no change", "x", "x", [], "none", [], []],
    ["unknown options refuse nothing", "x", "", undefined, "list", [], []],
    [
      "a list refuses removing a tag outside it",
      "x",
      "x;y",
      ["x"],
      "list",
      ["y"],
      [],
    ],
    ["free refuses a registered tag", "x;r", "x", ["x"], "free", ["r"], ["r"]],
    [
      "a registered tag in allowed is privileged",
      "x;r",
      "x",
      ["r"],
      "free",
      [],
      ["r"],
    ],
  ])("%s", (_name, next, original, allowed, mode, expected, registered) => {
    expect(
      tagsOutsideAllowed(next, original, allowed, mode, registered),
    ).toEqual(expected);
  });
});
