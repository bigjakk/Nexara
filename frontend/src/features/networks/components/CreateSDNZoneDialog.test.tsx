import { afterEach, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import type { UserEvent } from "@testing-library/user-event";
import { renderWithProviders } from "@/test/test-utils";
import { bodiesOf, listOf, stubApi } from "@/test/fetch-stub";
import { clusterAt } from "@/test/cluster-at";
import { makeNode } from "@/test/cluster.fixtures";
import { fill, setupUser } from "@/test/user";
import { CreateSDNZoneDialog } from "./CreateSDNZoneDialog";
import type { SDNZone } from "../types/network";

afterEach(() => {
  vi.unstubAllGlobals();
});

const SDN = "/api/v1/clusters/c1/sdn";
const SIMPLE: SDNZone = {
  zone: "zone01",
  type: "simple",
  ipam: "pve",
  dhcp: "dnsmasq",
  digest: "0f1e2d3c",
};

const VRF_ZONE: SDNZone = {
  zone: "zone01",
  type: "simple",
  ipam: "pve",
  "dedicated-vrf": 1,
  route: ["prefix=192.0.2.128/25,via=192.0.2.1"],
  digest: "0f1e2d3c",
};

// Proxmox's per-type zone editors (www/manager6/sdn/zones/*Edit.js): the type's
// fields and required ones, the preset built-in IPAM, and an edit that sends
// what changed with the digest of the read it opened with.
it.each<{
  name: string;
  zone?: SDNZone;
  steps: (user: UserEvent) => Promise<void>;
  /** The request's body; undefined when Save must stay disabled. */
  want?: { method: string; path: string; body: unknown };
}>([
  {
    name: "a VLAN zone without a bridge cannot be created",
    steps: async (user) => {
      await user.type(screen.getByLabelText("ID"), "zone01");
      fill(screen.getByLabelText("Type"), "vlan");
    },
  },
  {
    name: "a QinQ zone sends its service VLAN protocol",
    steps: async (user) => {
      await user.type(screen.getByLabelText("ID"), "zone01");
      fill(screen.getByLabelText("Type"), "qinq");
      await user.type(screen.getByLabelText("Bridge"), "vmbr0");
      await user.type(screen.getByLabelText("Service VLAN"), "100");
      fill(screen.getByLabelText("Service VLAN Protocol"), "802.1ad");
    },
    want: {
      method: "POST",
      path: `${SDN}/zones`,
      body: {
        zone: "zone01",
        type: "qinq",
        ipam: "pve",
        bridge: "vmbr0",
        tag: 100,
        "vlan-protocol": "802.1ad",
      },
    },
  },
  {
    name: "a simple zone's Automatic DHCP, with the preset IPAM",
    steps: async (user) => {
      await user.type(screen.getByLabelText("ID"), "zone01");
      await user.click(screen.getByLabelText("Automatic DHCP"));
    },
    want: {
      method: "POST",
      path: `${SDN}/zones`,
      body: { zone: "zone01", type: "simple", ipam: "pve", dhcp: "dnsmasq" },
    },
  },
  {
    name: "an EVPN zone sends its primary exit node",
    steps: async (user) => {
      await user.type(screen.getByLabelText("ID"), "zone01");
      fill(screen.getByLabelText("Type"), "evpn");
      await screen.findByRole("option", { name: "ctl01" });
      fill(screen.getByLabelText("Primary Controller"), "ctl01");
      await user.type(screen.getByLabelText("VRF-VXLAN Tag"), "9901");
      await screen.findByRole("option", { name: "pve-01" });
      fill(screen.getByLabelText("Primary Exit Node"), "pve-01");
    },
    want: {
      method: "POST",
      path: `${SDN}/zones`,
      body: {
        zone: "zone01",
        type: "evpn",
        ipam: "pve",
        controller: "ctl01",
        "vrf-vxlan": 9901,
        "exitnodes-primary": "pve-01",
      },
    },
  },
  {
    name: "an edit unticks DHCP by name, with its read's digest",
    zone: SIMPLE,
    steps: async (user) => {
      await user.click(await screen.findByLabelText("Automatic DHCP"));
    },
    want: {
      method: "PUT",
      path: `${SDN}/zones/zone01`,
      body: { delete: ["dhcp"], digest: "0f1e2d3c" },
    },
  },
  {
    name: "an edit of a zone with no IPAM keeps none, warns of none and sends no IPAM",
    zone: { zone: "zone01", type: "simple", digest: "0f1e2d3c" },
    steps: async (user) => {
      await user.type(await screen.findByLabelText("MTU"), "1400");
      expect(screen.queryByText(/editor requires this/)).toBeNull();
    },
    want: {
      method: "PUT",
      path: `${SDN}/zones/zone01`,
      body: { mtu: 1400, digest: "0f1e2d3c" },
    },
  },
  {
    name: "a simple zone's dedicated VRF with a static route, added in the dialog",
    steps: async (user) => {
      await user.type(screen.getByLabelText("ID"), "zone01");
      expect(screen.getByRole("button", { name: "Add" })).toBeDisabled();
      await user.click(screen.getByLabelText("Dedicated VRF"));
      await user.click(screen.getByRole("button", { name: "Add" }));
      await user.type(
        screen.getByLabelText("Destination prefix"),
        "192.0.2.128/25",
      );
      await user.type(screen.getByLabelText("Gateway"), "192.0.2.1");
      await user.click(screen.getByRole("button", { name: "Save" }));
    },
    want: {
      method: "POST",
      path: `${SDN}/zones`,
      body: {
        zone: "zone01",
        type: "simple",
        ipam: "pve",
        "dedicated-vrf": 1,
        route: ["prefix=192.0.2.128/25,via=192.0.2.1"],
      },
    },
  },
  {
    name: "an edit that removes the last route and unticks the VRF clears both by name",
    zone: VRF_ZONE,
    steps: async (user) => {
      await user.click(await screen.findByRole("button", { name: "Remove" }));
      await user.click(screen.getByLabelText("Dedicated VRF"));
    },
    want: {
      method: "PUT",
      path: `${SDN}/zones/zone01`,
      body: { delete: ["dedicated-vrf", "route"], digest: "0f1e2d3c" },
    },
  },
])("$name", async ({ zone, steps, want }) => {
  stubApi({
    [`${SDN}/zones/zone01`]: zone ?? SIMPLE,
    [`${SDN}/ipams`]: listOf([{ ipam: "pve", type: "pve" }]),
    [`${SDN}/dns`]: listOf([]),
    [`${SDN}/controllers`]: listOf([{ controller: "ctl01", type: "evpn" }]),
    "/api/v1/clusters/c1/nodes": listOf([
      makeNode({ name: "pve-01", pve_version: "9.3.1" }),
    ]),
  });
  const user = setupUser();
  renderWithProviders(
    <CreateSDNZoneDialog
      clusterId="c1"
      {...(zone ? { initialData: zone } : {})}
    />,
    { client: clusterAt("9.3") },
  );
  await user.click(
    screen.getByRole("button", {
      name: zone ? `Edit Zone ${zone.zone}` : "Create zone",
    }),
  );
  await steps(user);
  const save = screen.getByRole("button", { name: zone ? "Save" : "Create" });
  if (want === undefined) {
    expect(save).toBeDisabled();
    return;
  }
  await user.click(save);
  await waitFor(() => {
    expect(bodiesOf(want.method, want.path)).toEqual([want.body]);
  });
});

// Proxmox skips the existence check for the built-in pve IPAM, so this refusal
// means the token lacks SDN.Use on /sdn/ipams/pve (Zones.pm
// api_validate_property_references): the dialog says what to grant.
it("says what to grant when Proxmox cannot find the pve IPAM", async () => {
  stubApi(
    {
      [`${SDN}/ipams`]: listOf([{ ipam: "pve", type: "pve" }]),
      [`${SDN}/dns`]: listOf([]),
      "/api/v1/clusters/c1/nodes": listOf([makeNode({ name: "pve-01" })]),
    },
    {
      [`POST ${SDN}/zones`]: () =>
        new Response(
          JSON.stringify({
            error: "bad_request",
            message: "ipam: could not find ipam plugin pve",
          }),
          { status: 400, headers: { "Content-Type": "application/json" } },
        ),
    },
  );
  const user = setupUser();
  renderWithProviders(<CreateSDNZoneDialog clusterId="c1" />, {
    client: clusterAt("9.3"),
  });
  await user.click(screen.getByRole("button", { name: "Create zone" }));
  await user.type(screen.getByLabelText("ID"), "zone01");
  await user.click(screen.getByRole("button", { name: "Create" }));
  expect(
    await screen.findByText(/SDN\.Use on \/sdn\/ipams\/pve/),
  ).toBeInTheDocument();
});
