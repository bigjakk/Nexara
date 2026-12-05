import { afterEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import { renderWithProviders } from "@/test/test-utils";
import { stubApi } from "@/test/fetch-stub";
import { makeNode } from "@/test/cluster.fixtures";
import { grantPermissions } from "@/test/permissions";
import { setupUser } from "@/test/user";
import { ClusterBulkMenu } from "./ClusterBulkMenu";

afterEach(() => {
  vi.unstubAllGlobals();
  grantPermissions();
});

const node = (name: string, version: string) =>
  makeNode({ name, pve_version: version, status: "online" });

// The datacenter menu needs the API on every node (9.0.13), an execute grant,
// and Suspend takes a VM grant and Migrate a second online node.
describe("ClusterBulkMenu", () => {
  it.each([
    {
      granted: ["execute:container"],
      versions: ["9.1.2", "9.1.2"],
      items: ["Bulk start", "Bulk shutdown", "Bulk migrate"],
    },
    {
      granted: ["execute:vm"],
      versions: ["9.1.2"],
      items: ["Bulk start", "Bulk shutdown", "Bulk suspend (pause in RAM)"],
    },
    { granted: [], versions: ["9.1.2", "9.1.2"], items: null },
    { granted: ["execute:vm"], versions: ["9.1.2", "9.0.12"], items: null },
  ])("with $granted on $versions offers $items", async (c) => {
    grantPermissions(...c.granted);
    stubApi({});
    renderWithProviders(
      <ClusterBulkMenu
        clusterId="c1"
        clusterPveVersion="9.1"
        nodes={c.versions.map((v, i) =>
          node(`pve-0${String(i + 1)}`, `pve-manager/${v}/abc`),
        )}
      />,
    );
    const menu = screen.queryByRole("button", { name: "Bulk actions" });
    if (c.items === null) {
      expect(menu).toBeNull();
      return;
    }
    await setupUser().click(menu as HTMLElement);
    await waitFor(() => {
      expect(
        screen.queryAllByRole("menuitem").map((item) => item.textContent),
      ).toEqual(c.items);
    });
  });
});
