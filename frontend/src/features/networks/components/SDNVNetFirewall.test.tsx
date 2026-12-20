import { afterEach, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { bodiesOf, listOf, stubApi } from "@/test/fetch-stub";
import { grantPermissions } from "@/test/permissions";
import { createTestQueryClient, renderWithProviders } from "@/test/test-utils";
import { rulesKey } from "../api/firewall-rule-queries";
import { directionsOffered } from "../lib/firewall-rules";
import { SDNVNetFirewall } from "./SDNVNetFirewall";

vi.mock("sonner", async () => (await import("@/test/mocks")).sonnerMock());

const DIGEST = "0123456789abcdef0123456789abcdef01234567";
const VNETS = "/api/v1/clusters/c1/sdn/vnets?running=1";
const RULES = "/api/v1/clusters/c1/sdn/vnets/vnet01/firewall/rules";

afterEach(() => {
  vi.unstubAllGlobals();
});

// The picker lists the applied VNets (?running=1), the rules are the picked
// VNet's, a write goes to its path with the list's digest, and a VNet rule
// takes the forward direction only.
it("reads the running VNets and writes the picked VNet's rules", async () => {
  grantPermissions("manage:network");
  const vnets = [{ vnet: "vnet01", zone: "zone01" }];
  const rules = [
    { pos: 0, type: "forward", action: "DROP", enable: 1, digest: DIGEST },
  ];
  const { sent } = stubApi({ [VNETS]: listOf(vnets), [RULES]: listOf(rules) });
  // With both lists cached the grid draws inside render(), so nothing waits on
  // its cold first draw, which took a loaded run past findBy's second; getBy
  // fails at once if a seed stops matching its query. Both are read again on
  // mount, so the last check still finds the reads on the wire.
  const client = createTestQueryClient({ keepCache: true });
  client.setQueryData(["sdn", "vnets", "c1", "running"], vnets);
  client.setQueryData(
    rulesKey({ ruleSet: "vnet", clusterId: "c1", id: "vnet01" }),
    rules,
  );
  const user = userEvent.setup();
  renderWithProviders(<SDNVNetFirewall clusterId="c1" />, {
    client,
    router: false,
  });

  await user.click(screen.getByRole("checkbox", { name: "Rule 0 on" }));
  await waitFor(() => {
    expect(bodiesOf("PUT", `${RULES}/0`)).toEqual([
      { enable: 0, digest: DIGEST },
    ]);
  });
  expect(sent).toEqual(
    expect.arrayContaining([`GET ${VNETS}`, `GET ${RULES}`]),
  );
  expect(directionsOffered("vnet", "9.3")).toEqual(["forward"]);
});
