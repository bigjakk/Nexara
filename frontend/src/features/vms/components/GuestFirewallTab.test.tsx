import { afterEach, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import { bodiesOf, listOf, stubApi } from "@/test/fetch-stub";
import { grantPermissions } from "@/test/permissions";
import { setupUser } from "@/test/user";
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

// A guest's IP sets are the guest's own firewall tree, not the cluster's: the
// set is listed and created under /vms/{vmid}/firewall/ipset.
it("adds an IP set on the guest's own firewall tree", async () => {
  grantPermissions("view:network", "manage:network");
  stubApi({
    [`${C}/firewall/options`]: { enable: 1 },
    [`${C}/vms/101/firewall/options`]: { enable: true, digest: "d" },
    [`${C}/vms/vm-01/config`]: {
      net0: "virtio=02:00:00:00:00:01,bridge=vmbr0",
    },
    [`${C}/vms/101/firewall/rules`]: listOf([]),
    [`${C}/vms/101/firewall/ipset`]: listOf([]),
  });
  const user = setupUser();
  renderWithProviders(
    <GuestFirewallTab clusterId="c1" vmId="vm-01" vmid={101} kind="vm" />,
    { router: false },
  );

  await user.click(await screen.findByRole("button", { name: "IP sets" }));
  await user.click(await screen.findByRole("button", { name: "Add IP set" }));
  await user.type(await screen.findByLabelText("Name"), "set01");
  await user.click(screen.getByRole("button", { name: "Create" }));

  await waitFor(() => {
    expect(bodiesOf("POST", `${C}/vms/101/firewall/ipset`)).toEqual([
      { name: "set01" },
    ]);
  });
});
