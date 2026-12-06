import { describe, expect, it } from "vitest";
import { splitOCIReference } from "./oci-reference";

describe("splitOCIReference", () => {
  it.each([
    ["docker.io/library/alpine:3.19", "docker.io/library/alpine", "3.19"],
    ["registry.example.com:5000/app", "registry.example.com:5000/app", ""],
    ["alpine", "alpine", ""],
  ])("splits %s", (value, repo, tag) => {
    expect(splitOCIReference(value)).toEqual({ repo, tag });
  });

  it("rejects what is not a repository", () => {
    expect(splitOCIReference("https://x/y")).toBeNull();
  });
});
