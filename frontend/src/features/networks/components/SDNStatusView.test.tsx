import { afterEach, expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";
import { renderWithProviders } from "@/test/test-utils";
import { listOf, stubApi } from "@/test/fetch-stub";
import { setupUser } from "@/test/user";
import { SDNStatusView } from "./SDNStatusView";

afterEach(() => {
  vi.unstubAllGlobals();
});

const C = "/api/v1/clusters/c1";
const Z = `${C}/sdn/zones/zone01/nodes/pve-01`;

// The grid is node by zone, an unreadable node says so in its row, and a cell
// opens the zone on that node: an EVPN zone on a 9.1+ node adds Bridges
// (guests linked), IP-VRF and MAC-VRF.
it("shows each node's zones, flags an unreadable node and opens a zone's detail", async () => {
  stubApi({
    [`${C}/sdn/status`]: {
      nodes: [
        {
          node: "pve-01",
          zones: [{ zone: "zone01", status: "available" }],
        },
        { node: "pve-02", zones: [], error: "could not read" },
        { node: "pve-03", zones: [], offline: true },
      ],
    },
    [C]: { id: "c1", pve_version: "9.2" },
    [`${C}/nodes`]: listOf([
      { name: "pve-01", pve_version: "9.2.1" },
      { name: "pve-02", pve_version: "9.2.1" },
    ]),
    [`${C}/sdn/zones?running=1`]: listOf([{ zone: "zone01", type: "evpn" }]),
    [`${C}/vms`]: listOf([
      { id: "v1", vmid: 100, name: "linux01", type: "qemu" },
    ]),
    [`${Z}/content`]: listOf([{ vnet: "vnet01", status: "available" }]),
    [`${Z}/bridges`]: listOf([
      {
        name: "vnet01",
        vlan_filtering: "0",
        ports: [{ name: "tap100i0", vmid: 100, index: "net0" }],
      },
    ]),
    [`${Z}/ip-vrf`]: listOf([
      { ip: "192.0.2.0/24", metric: 20, protocol: "bgp", nexthops: ["eth0"] },
    ]),
  });
  const user = setupUser();
  renderWithProviders(<SDNStatusView clusterId="c1" />);

  expect(await screen.findByText("Could not read this node.")).toBeVisible();
  expect(screen.getByText("Offline")).toBeVisible();
  await user.click(
    await screen.findByRole("button", { name: "zone01 on pve-01" }),
  );
  expect(await screen.findByText("vnet01")).toBeVisible();
  await user.click(screen.getByRole("button", { name: "Bridges" }));
  expect(
    await screen.findByRole("link", { name: "linux01 (100)" }),
  ).toBeVisible();
  await user.click(screen.getByRole("button", { name: "IP-VRF" }));
  expect(await screen.findByText("192.0.2.0/24")).toBeVisible();
  expect(screen.getByRole("button", { name: "MAC-VRF" })).toBeVisible();
});

// With no zone the grid is not drawn; the notice shows, and a node that could
// not be read is still reported.
it("says there are no zones and keeps an unreadable node's row", async () => {
  stubApi({
    [`${C}/sdn/status`]: {
      nodes: [
        { node: "pve-01", zones: [] },
        { node: "pve-02", zones: [], error: "could not read" },
      ],
    },
    [C]: { id: "c1", pve_version: "9.2" },
    [`${C}/nodes`]: listOf([]),
    [`${C}/sdn/zones?running=1`]: listOf([]),
  });
  renderWithProviders(<SDNStatusView clusterId="c1" />);

  expect(await screen.findByText(/No zones are configured/)).toBeVisible();
  expect(screen.getByText("Could not read this node.")).toBeVisible();
  expect(screen.queryByText("pve-01")).toBeNull();
});
