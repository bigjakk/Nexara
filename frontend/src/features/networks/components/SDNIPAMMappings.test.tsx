import { afterEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import { renderWithProviders } from "@/test/test-utils";
import { bodiesOf, stubApi } from "@/test/fetch-stub";
import { setupUser } from "@/test/user";
import { SDNIPAMMappings } from "./SDNIPAMMappings";

afterEach(() => {
  vi.unstubAllGlobals();
});

const base = "/api/v1/clusters/c1";
const ips = `${base}/sdn/vnets/vnet01/ips`;
const mapping = {
  zone: "zone01",
  vnet: "vnet01",
  subnet: "192.0.2.0/24",
  ip: "192.0.2.10",
  mac: "02:00:00:00:00:01",
  vmid: 100,
  hostname: "linux01",
};

function render(reads: Record<string, unknown> = {}) {
  stubApi({
    [`${base}/sdn/ipams`]: { items: [{ ipam: "pve", type: "pve" }] },
    [`${base}/sdn/ipams/pve/status`]: {
      items: [{ ...mapping, gateway: undefined }],
    },
    [`${base}/vms`]: { items: [] },
    ...reads,
  });
  const user = setupUser();
  renderWithProviders(<SDNIPAMMappings clusterId="c1" canEdit canRemove />);
  return user;
}

// Add sends ip and mac to the VNet's route; an edit keeps the MAC fixed and
// sends the new IP with the VMID; a delete names ip and mac in the query.
describe("SDNIPAMMappings", () => {
  it("adds, edits and removes a mapping through the VNet's ips route", async () => {
    const user = render();
    await user.click(
      await screen.findByRole("button", {
        name: "Add a mapping to VNet vnet01",
      }),
    );
    await user.type(screen.getByLabelText("IP address"), "192.0.2.20");
    await user.type(screen.getByLabelText("MAC address"), "02:00:00:00:00:02");
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => {
      expect(bodiesOf("POST", ips)).toEqual([
        { zone: "zone01", ip: "192.0.2.20", mac: "02:00:00:00:00:02" },
      ]);
    });

    await user.click(
      await screen.findByRole("button", {
        name: "Edit mapping 02:00:00:00:00:01",
      }),
    );
    const ip = screen.getByLabelText("IP address");
    await user.clear(ip);
    await user.type(ip, "192.0.2.11");
    expect(screen.getByLabelText("MAC address")).toBeDisabled();
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => {
      expect(bodiesOf("PUT", ips)).toEqual([
        {
          zone: "zone01",
          ip: "192.0.2.11",
          mac: "02:00:00:00:00:01",
          vmid: 100,
        },
      ]);
    });

    await user.click(
      screen.getByRole("button", { name: "Delete mapping 02:00:00:00:00:01" }),
    );
    await user.click(screen.getByRole("button", { name: "Remove mapping" }));
    await waitFor(() => {
      expect(
        vi
          .mocked(fetch)
          .mock.calls.some(
            ([url, init]) =>
              init?.method === "DELETE" &&
              url ===
                `${ips}?zone=zone01&ip=192.0.2.10&mac=02%3A00%3A00%3A00%3A00%3A01`,
          ),
      ).toBe(true);
    });
  });

  it("says so when the cluster has no built-in IPAM", async () => {
    render({
      [`${base}/sdn/ipams`]: { items: [{ ipam: "nb", type: "netbox" }] },
    });
    expect(await screen.findByText(/has none/)).toBeInTheDocument();
  });
});
