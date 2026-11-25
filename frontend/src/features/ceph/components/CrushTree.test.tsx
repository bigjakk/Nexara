import { describe, expect, it } from "vitest";
import { render, screen } from "@testing-library/react";

import { CrushTree } from "./CrushTree";

describe("CrushTree", () => {
  // PVE lists CRUSH rules by name only; each shows under its own name.
  it("lists each CRUSH rule by name", () => {
    render(
      <CrushTree
        osds={[]}
        crushRules={[{ name: "replicated_rule" }, { name: "ssd_rule" }]}
      />,
    );
    expect(screen.getByText("replicated_rule")).toBeTruthy();
    expect(screen.getByText("ssd_rule")).toBeTruthy();
  });
});
