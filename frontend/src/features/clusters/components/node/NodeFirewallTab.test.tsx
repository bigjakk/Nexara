import { afterEach, expect, it, vi } from "vitest";
import { screen, waitFor, within } from "@testing-library/react";
import { bodiesOf, listOf, stubApi } from "@/test/fetch-stub";
import { grantPermissions } from "@/test/permissions";
import { setupUser } from "@/test/user";
import { renderWithProviders } from "@/test/test-utils";
import { FirewallTab } from "./NodeFirewallTab";

vi.mock("sonner", async () => (await import("@/test/mocks")).sonnerMock());

const NODE = "/api/v1/clusters/c1/nodes/pve-01/firewall";
const OPTIONS = `${NODE}/options`;

afterEach(() => {
  vi.unstubAllGlobals();
});

function setup(options: Record<string, unknown>) {
  grantPermissions("view:network", "manage:network");
  const api = stubApi({
    [OPTIONS]: options,
    [`${NODE}/rules`]: listOf([]),
  });
  renderWithProviders(<FirewallTab clusterId="c1" nodeName="pve-01" />, {
    router: false,
  });
  return api;
}

// The Firewall switch stops this node's rules at once, so it asks first and
// sends only the digest of the read it was made from.
it("turns the node firewall off only on confirm, with the digest it read", async () => {
  const api = setup({ enable: true, digest: "d1" });
  const user = setupUser();

  await user.click(await screen.findByRole("button", { name: "Turn off" }));
  const dialog = await screen.findByRole("alertdialog");
  expect(api.writes()).toEqual([]);
  await user.click(within(dialog).getByRole("button", { name: "Turn off" }));

  await waitFor(() => {
    expect(bodiesOf("PUT", OPTIONS)).toEqual([{ enable: 0, digest: "d1" }]);
  });
});

// An emptied integer is reset with delete, not sent as an empty value; the
// node's own state shows a firewall that is off above the rules.
it("resets an emptied integer with delete and says the firewall is off", async () => {
  setup({ enable: false, nf_conntrack_max: 65536, digest: "d1" });
  const user = setupUser();

  expect(
    await screen.findByText(/This node's firewall is off/),
  ).toBeInTheDocument();
  const field = await screen.findByRole("textbox", {
    name: "nf_conntrack_max",
  });
  await user.clear(field);
  await user.tab();

  await waitFor(() => {
    expect(bodiesOf("PUT", OPTIONS)).toEqual([
      { delete: ["nf_conntrack_max"], digest: "d1" },
    ]);
  });
});
