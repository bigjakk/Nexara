import { afterEach, expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";
import { renderWithProviders } from "@/test/test-utils";
import { listOf, stubApi } from "@/test/fetch-stub";
import { makeNode } from "@/test/cluster.fixtures";
import { CPUFlagsField } from "./CPUFlagsField";

afterEach(() => {
  vi.unstubAllGlobals();
});

// A custom CPU model may run on any node: a flag one node supports is not on
// every node, which it used to read as supported.
it("says a custom model's flag that one node lacks is not on every node", async () => {
  stubApi({
    "/api/v1/clusters/c1/qemu/cpu-flags": listOf([
      { name: "aes", supported_on: ["pve-01", "pve-02"] },
      { name: "pcid", supported_on: ["pve-01"] },
    ]),
    "/api/v1/clusters/c1/nodes": listOf([
      makeNode({ id: "n1", name: "pve-01" }),
      makeNode({ id: "n2", name: "pve-02" }),
    ]),
  });
  renderWithProviders(
    <CPUFlagsField
      clusterId="c1"
      nodeName=""
      states={{}}
      onChange={vi.fn()}
      allFlags
    />,
  );
  const badge = await screen.findByText("not on every node");
  expect(badge).toHaveAttribute("title", "Supported only on: pve-01");
  expect(screen.getAllByText("not on every node")).toHaveLength(1);
});
