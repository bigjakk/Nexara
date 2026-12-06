import { afterEach, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";

import { listOf, stubApi } from "@/test/fetch-stub";
import { grantPermissions } from "@/test/permissions";
import { renderWithProviders } from "@/test/test-utils";
import { InterfaceFormDialog } from "./InterfaceFormDialog";

afterEach(() => {
  vi.unstubAllGlobals();
});

const ZONES = "/api/v1/clusters/c1/sdn/zones?running=1";

// The VRF field offers the applied dedicated-VRF zones as vrf_<zone>, and is a
// plain text field, asking nothing, without view:network.
it.each([
  { permissions: ["view:network"], offered: true },
  { permissions: [], offered: false },
])(
  "VRF with $permissions: choices $offered",
  async ({ permissions, offered }) => {
    grantPermissions(...permissions);
    const stub = stubApi({
      [ZONES]: listOf([{ zone: "zone01", type: "simple", "dedicated-vrf": 1 }]),
      "/api/v1/clusters/c1/networks/pve-01": listOf([]),
    });
    renderWithProviders(
      <InterfaceFormDialog
        clusterId="c1"
        nodeName="pve-01"
        nodeVersion="pve-manager/9.3.1/0123abcd"
        open
        onOpenChange={() => undefined}
      />,
    );
    const field = await screen.findByLabelText("VRF");
    if (offered) {
      await waitFor(() => {
        expect(field).toHaveAttribute("list", "iface-vrf-choices");
      });
      expect(
        document.querySelector('#iface-vrf-choices option[value="vrf_zone01"]'),
      ).not.toBeNull();
    } else {
      expect(field).not.toHaveAttribute("list");
      expect(stub.sent).not.toContain(`GET ${ZONES}`);
    }
  },
);
