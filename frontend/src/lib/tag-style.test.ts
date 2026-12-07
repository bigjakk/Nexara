import { describe, expect, it } from "vitest";
import { styleTags } from "./tag-style";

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
