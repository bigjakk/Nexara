import { afterEach, expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";
import { renderWithProviders } from "@/test/test-utils";
import { listOf, stubApi } from "@/test/fetch-stub";
import { grantPermissions } from "@/test/permissions";
import { DRSRulesTable } from "./DRSRulesTable";

afterEach(() => {
  vi.unstubAllGlobals();
  grantPermissions();
});

// An HA rule Proxmox finds infeasible is on, with errors, as the HA tab shows
// it: neither Enabled, as it is not applied, nor Disabled, as it is not off.
it("says an HA rule with errors is enabled, with errors", async () => {
  grantPermissions("view:drs");
  stubApi({
    "/api/v1/clusters/c1/drs/rules": listOf([]),
    "/api/v1/clusters/c1/drs/ha-rules": listOf([
      {
        id: "00000000-0000-0000-0000-000000000000",
        cluster_id: "c1",
        rule_type: "affinity",
        vm_ids: [101, 102],
        node_names: [],
        enabled: true,
        has_errors: true,
        source: "ha",
        ha_rule_name: "rule01",
        created_at: "",
        updated_at: "",
      },
    ]),
  });
  renderWithProviders(<DRSRulesTable clusterId="c1" canDelete={false} />);
  expect(await screen.findByText("Enabled, with errors")).toBeInTheDocument();
  expect(screen.queryByText("Disabled")).not.toBeInTheDocument();
});
