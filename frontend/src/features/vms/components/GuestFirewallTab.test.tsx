import { afterEach, expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";
import { listOf, stubApi } from "@/test/fetch-stub";
import { grantPermissions } from "@/test/permissions";
import { renderWithProviders } from "@/test/test-utils";
import { GuestFirewallTab } from "./GuestFirewallTab";

vi.mock("sonner", async () => (await import("@/test/mocks")).sonnerMock());

const C = "/api/v1/clusters/c1";

afterEach(() => {
  vi.unstubAllGlobals();
});

// pve-firewall filters a guest's traffic only on a network device with
// firewall=1: with both firewalls on and no device ticked, that is what the
// tab names as keeping the rules from applying.
it("names a network device without Firewall ticked as what keeps the rules from applying", async () => {
  grantPermissions("view:network");
  stubApi({
    [`${C}/firewall/options`]: { enable: 1 },
    [`${C}/vms/101/firewall/options`]: { enable: true, digest: "d" },
    [`${C}/vms/vm-01/config`]: {
      net0: "virtio=02:00:00:00:00:01,bridge=vmbr0",
    },
    [`${C}/vms/101/firewall/rules`]: listOf([]),
  });
  renderWithProviders(
    <GuestFirewallTab clusterId="c1" vmId="vm-01" vmid={101} kind="vm" />,
    { router: false },
  );

  expect(
    await screen.findByText("No network device has Firewall ticked."),
  ).toBeInTheDocument();
  expect(
    screen.queryByText("The cluster firewall is off."),
  ).not.toBeInTheDocument();
  expect(
    screen.queryByText("This guest's firewall is off."),
  ).not.toBeInTheDocument();
});
