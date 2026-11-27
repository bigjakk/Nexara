import { describe, expect, it } from "vitest";
import {
  buildEnv,
  envProblem,
  isMaskedEnv,
  parseEnv,
  type EnvVariable,
} from "./ct-env";

describe("parseEnv and buildEnv", () => {
  // pve-container's env: NAME=value entries joined with NULs.
  it.each<[string, string, EnvVariable[]]>([
    ["one variable", "HZ=1", [{ name: "HZ", value: "1" }]],
    [
      "two, one with a space",
      "HZ=1\0HZ2=a b",
      [
        { name: "HZ", value: "1" },
        { name: "HZ2", value: "a b" },
      ],
    ],
    // EnvEdit.js's split('=') would keep only "a".
    [
      "a value with an = of its own",
      "URL=a=b",
      [{ name: "URL", value: "a=b" }],
    ],
    ["an empty value", "EMPTY=", [{ name: "EMPTY", value: "" }]],
  ])("round-trips %s", (_name, env, vars) => {
    expect(parseEnv(env)).toEqual(vars);
    expect(buildEnv(vars)).toBe(env);
  });

  // EnvEdit.js drops a variable without a name; with none left the Save
  // sends delete=env.
  it("builds no entry for a variable without a name", () => {
    expect(buildEnv([{ name: "", value: "" }])).toBe("");
  });

  it("never reads the mask as an environment", () => {
    expect(isMaskedEnv("**********")).toBe(true);
    expect(isMaskedEnv("HZ=1")).toBe(false);
  });
});

describe("envProblem", () => {
  it.each<[string, EnvVariable[], ReturnType<typeof envProblem>]>([
    ["nothing for a blank row", [{ name: "", value: "" }], null],
    ["a value without a name", [{ name: "", value: "1" }], "nameMissing"],
    ["an = in a name", [{ name: "A=B", value: "1" }], "name"],
    ["a space in a name", [{ name: "A B", value: "1" }], "name"],
    // Perl's \w is Unicode-aware on the decoded parameter.
    ["nothing for a non-ASCII letter", [{ name: "Ä1_x", value: "1" }], null],
    ["a control character", [{ name: "A", value: "a\u0001" }], "value"],
    ["nothing for a tab", [{ name: "A", value: "a\tb" }], null],
  ])("finds %s", (_name, vars, want) => {
    expect(envProblem(vars)).toBe(want);
  });
});
