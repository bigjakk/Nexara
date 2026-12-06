import { afterEach, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { bodiesOf, listOf, stubApi } from "@/test/fetch-stub";
import { grantPermissions } from "@/test/permissions";
import { renderWithProviders } from "@/test/test-utils";
import { directionsOffered } from "../lib/firewall-rules";
import { SDNVNetFirewall } from "./SDNVNetFirewall";

vi.mock("sonner", async () => (await import("@/test/mocks")).sonnerMock());

const DIGEST = "0123456789abcdef0123456789abcdef01234567";
const RULES = "/api/v1/clusters/c1/sdn/vnets/vnet01/firewall/rules";

afterEach(() => {
  vi.unstubAllGlobals();
});

// The picker lists the applied VNets (?running=1), the rules are the picked
// VNet's, a write goes to its path with the list's digest, and a VNet rule
// takes the forward direction only.
it("reads the running VNets and writes the picked VNet's rules", async () => {
  grantPermissions("manage:network");
  stubApi({
    "/api/v1/clusters/c1/sdn/vnets?running=1": listOf([
      { vnet: "vnet01", zone: "zone01" },
    ]),
    [RULES]: listOf([
      { pos: 0, type: "forward", action: "DROP", enable: 1, digest: DIGEST },
    ]),
  });
  const user = userEvent.setup();
  renderWithProviders(<SDNVNetFirewall clusterId="c1" />, { router: false });

  await user.click(await screen.findByRole("checkbox", { name: "Rule 0 on" }));
  await waitFor(() => {
    expect(bodiesOf("PUT", `${RULES}/0`)).toEqual([
      { enable: 0, digest: DIGEST },
    ]);
  });
  expect(directionsOffered("vnet", "9.3")).toEqual(["forward"]);
});
