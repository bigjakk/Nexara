import type { ReactElement } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import { renderWithProviders } from "@/test/test-utils";
import { bodiesOf, stubApi } from "@/test/fetch-stub";
import { setupUser } from "@/test/user";
import { CreateSDNZoneDialog } from "./CreateSDNZoneDialog";
import { CreateSDNControllerDialog } from "./CreateSDNControllerDialog";
import { CreateSDNIPAMDialog } from "./CreateSDNIPAMDialog";
import { CreateSDNDNSDialog } from "./CreateSDNDNSDialog";
import { clusterAt } from "@/test/cluster-at";

afterEach(() => {
  vi.unstubAllGlobals();
});

const ZONE01 = {
  zone: "zone01",
  type: "simple",
  nodes: "pve-01",
  dnszone: "example.com",
};
const CTL01 = {
  controller: "ctl01",
  type: "bgp",
  loopback: "lo",
  peers: "192.0.2.5",
};
// The zone and controller editors fill from their objects' own reads.
const READS = {
  "/api/v1/clusters/c1/sdn/zones/zone01": ZONE01,
  "/api/v1/clusters/c1/sdn/controllers/ctl01": CTL01,
};
const zone = <CreateSDNZoneDialog clusterId="c1" initialData={ZONE01} />;

// A cleared field goes to delete and an untouched one is not sent.
describe("SDN editors — clearing a field", () => {
  it.each<[string, ReactElement, string, string, string, unknown]>([
    [
      "zone",
      zone,
      "Edit Zone zone01",
      "pve-01",
      "zones/zone01",
      { delete: ["nodes"] },
    ],
    [
      "controller",
      <CreateSDNControllerDialog key="c" clusterId="c1" initialData={CTL01} />,
      "Edit Controller ctl01",
      "lo",
      "controllers/ctl01",
      { delete: ["loopback"] },
    ],
    [
      "ipam",
      <CreateSDNIPAMDialog
        key="i"
        clusterId="c1"
        initialData={{
          ipam: "ipam01",
          type: "netbox",
          url: "https://ipam.example.com",
          section: 3,
        }}
      />,
      "Edit IPAM ipam01",
      "https://ipam.example.com",
      "ipams/ipam01",
      { delete: ["url"] },
    ],
    [
      "dns",
      <CreateSDNDNSDialog
        key="d"
        clusterId="c1"
        initialData={{
          dns: "dns01",
          type: "powerdns",
          url: "https://dns.example.com",
        }}
      />,
      "Edit DNS dns01",
      "https://dns.example.com",
      "dns/dns01",
      { delete: ["url"] },
    ],
  ])("%s", async (_name, ui, opener, shown, path, want) => {
    stubApi(READS);
    const user = setupUser();
    renderWithProviders(ui, { client: clusterAt("9.0.0") });
    await user.click(screen.getByRole("button", { name: opener }));
    await user.clear(await screen.findByDisplayValue(shown));
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => {
      expect(bodiesOf("PUT", `/api/v1/clusters/c1/sdn/${path}`)).toEqual([
        want,
      ]);
    });
  });

  // Before PVE 8.1 a PUT replaces the section and refuses delete, and the
  // version is empty until a cluster's first sync: both send the body whole.
  it.each([["8.0.4"], [""]])(
    "sends the full body when the version is %j",
    async (version) => {
      stubApi(READS);
      const user = setupUser();
      renderWithProviders(zone, { client: clusterAt(version) });
      await user.click(
        screen.getByRole("button", { name: "Edit Zone zone01" }),
      );
      await user.clear(await screen.findByDisplayValue("pve-01"));
      await user.click(screen.getByRole("button", { name: "Save" }));
      await waitFor(() => {
        expect(bodiesOf("PUT", "/api/v1/clusters/c1/sdn/zones/zone01")).toEqual(
          [{ dnszone: "example.com" }],
        );
      });
    },
  );
});

// Only phpIPAM takes a section (Ipams/PhpIpamPlugin.pm options): NetBox refuses
// one. Both pin a self-signed certificate by its fingerprint (PVE 8.4).
describe("CreateSDNIPAMDialog — fields by type", () => {
  it.each([
    ["netbox", false],
    ["phpipam", true],
  ])("a %s IPAM shows Section: %s", async (type, shown) => {
    stubApi(READS);
    const user = setupUser();
    renderWithProviders(
      <CreateSDNIPAMDialog
        clusterId="c1"
        initialData={{ ipam: "ipam01", type, url: "https://ipam.example.com" }}
      />,
      { client: clusterAt("9.0.0") },
    );
    await user.click(screen.getByRole("button", { name: "Edit IPAM ipam01" }));
    await screen.findByDisplayValue("https://ipam.example.com");
    expect(screen.queryByLabelText("Section") !== null).toBe(shown);
    expect(screen.getByLabelText("Fingerprint")).toBeInTheDocument();
  });
});
