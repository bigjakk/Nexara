import { afterEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import { renderWithProviders } from "@/test/test-utils";
import { bodiesOf, stubApi } from "@/test/fetch-stub";
import { setupUser } from "@/test/user";
import { CreateSDNSubnetDialog } from "./CreateSDNSubnetDialog";
import { clusterAt } from "@/test/cluster-at";

afterEach(() => {
  vi.unstubAllGlobals();
});

// Proxmox hands dhcp-range back as an array of objects; the form once resent
// it as a string-typed field (a 400), and a changed gateway must not touch the ranges.
describe("CreateSDNSubnetDialog — edit", () => {
  it("sends only the gateway when only the gateway changed", async () => {
    stubApi({});
    const user = setupUser();
    renderWithProviders(
      <CreateSDNSubnetDialog
        clusterId="c1"
        vnet="vnet01"
        initialData={{
          subnet: "zone01-192.0.2.0-24",
          gateway: "192.0.2.1",
          snat: 1,
          "dhcp-range": [
            { "start-address": "192.0.2.10", "end-address": "192.0.2.20" },
            { "start-address": "192.0.2.30", "end-address": "192.0.2.40" },
          ],
        }}
      />,
      { client: clusterAt("9.0.0") },
    );

    await user.click(
      screen.getByRole("button", { name: "Edit Subnet zone01-192.0.2.0-24" }),
    );
    const gateway = await screen.findByDisplayValue("192.0.2.1");
    await user.clear(gateway);
    await user.type(gateway, "192.0.2.2");
    await user.click(screen.getByRole("button", { name: "Save" }));

    await waitFor(() => {
      expect(
        bodiesOf(
          "PUT",
          "/api/v1/clusters/c1/sdn/vnets/vnet01/subnets/zone01-192.0.2.0-24",
        ),
      ).toEqual([{ gateway: "192.0.2.2" }]);
    });
  });
});
