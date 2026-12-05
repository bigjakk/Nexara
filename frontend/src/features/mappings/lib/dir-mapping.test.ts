import { describe, expect, it } from "vitest";
import {
  buildDirMappingEntry,
  dirPathProblem,
  parseDirMappingEntry,
} from "./dir-mapping";

describe("dirPathProblem", () => {
  it.each([
    ["/mnt/share", true],
    ["/srv/a b", true],
    ["/usrlocal/x", true],
    ["/", false],
    ["mnt/share", false],
    ["/mnt/a,node=pve-02", false],
    ["/mnt/(a)", false],
    ["/mnt/a ", false],
    ["/mnt/../etc", false],
    ["/mnt//a", false],
    ["/mnt/a/", false],
    ["/etc", false],
    ["/var/lib/x", false],
    ["/home/alice", false],
  ])("%s is accepted: %s", (path, ok) => {
    expect(dirPathProblem(path) === "").toBe(ok);
  });
});

describe("directory entries", () => {
  it("round-trips in either key order", () => {
    expect(parseDirMappingEntry("path=/mnt/a b,node=pve-01")).toEqual({
      node: "pve-01",
      path: "/mnt/a b",
    });
    expect(buildDirMappingEntry({ node: "pve-01", path: "/mnt/a" })).toBe(
      "node=pve-01,path=/mnt/a",
    );
  });
});
