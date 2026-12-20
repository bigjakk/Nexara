import { afterEach, expect, it, vi } from "vitest";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { bodiesOf, listOf, stubApi } from "@/test/fetch-stub";
import { grantPermissions } from "@/test/permissions";
import { renderWithProviders } from "@/test/test-utils";
import { rulesKey } from "../api/firewall-rule-queries";
import { FirewallRulesGrid } from "./FirewallRulesGrid";
import type { FirewallRule } from "../types/network";

vi.mock("sonner", async () => (await import("@/test/mocks")).sonnerMock());

const RULES_PATH = "/api/v1/clusters/c1/firewall/groups/sg01/rules";
const DIGEST = "0123456789abcdef0123456789abcdef01234567";
// Rule 1 names an alias that no longer exists: Proxmox lists it with errors.
const RULES: FirewallRule[] = [
  { pos: 0, type: "in", action: "ACCEPT", enable: 1, digest: DIGEST },
  {
    pos: 1,
    type: "in",
    action: "DROP",
    source: "alias01",
    enable: 1,
    errors: { source: "no such alias 'alias01'" },
    digest: DIGEST,
  },
  { pos: 2, type: "out", action: "ACCEPT", enable: 0, digest: DIGEST },
];

afterEach(() => {
  vi.unstubAllGlobals();
});

// On resends only enable, a move only moveto (Proxmox puts the rule in front
// of the one at moveto), each with the list's digest; a field Proxmox could
// not parse is red with its message, and the row says Proxmox skips it.
it("toggles a rule, moves one down and flags one Proxmox skips", async () => {
  grantPermissions("manage:network", "delete:network");
  stubApi({ [RULES_PATH]: listOf(RULES) });
  const user = userEvent.setup();
  renderWithProviders(
    <FirewallRulesGrid
      target={{ ruleSet: "group", clusterId: "c1", id: "sg01" }}
      title="Rules"
      subject="the rules of security group sg01"
    />,
    { router: false },
  );

  const source = await screen.findByText("alias01");
  expect(source.closest("td")).toHaveAttribute(
    "title",
    "no such alias 'alias01'",
  );
  expect(screen.getByText("Proxmox skips this rule")).toBeInTheDocument();

  await user.click(screen.getByRole("checkbox", { name: "Rule 0 on" }));
  await waitFor(() => {
    expect(bodiesOf("PUT", `${RULES_PATH}/0`)).toEqual([
      { enable: 0, digest: DIGEST },
    ]);
  });
  const down = screen.getByRole("button", { name: "Move rule 1 down" });
  await waitFor(() => {
    expect(down).toBeEnabled();
  });
  await user.click(down);
  await waitFor(() => {
    expect(bodiesOf("PUT", `${RULES_PATH}/1`)).toEqual([
      { moveto: 3, digest: DIGEST },
    ]);
  });
});

// A move that leaves a match-all inbound DROP with fewer rules ahead of it can
// cut a host off (lockOutRisk), so it asks first and is sent only on confirm.
it("asks before moving a node's drop-all above the rule that lets SSH in", async () => {
  grantPermissions("manage:network");
  const nodeRules = "/api/v1/clusters/c1/nodes/pve-01/firewall/rules";
  const api = stubApi({
    [nodeRules]: listOf([
      {
        pos: 0,
        type: "in",
        action: "ACCEPT",
        proto: "tcp",
        dport: "22",
        enable: 1,
        digest: DIGEST,
      },
      { pos: 1, type: "in", action: "DROP", enable: 1, digest: DIGEST },
    ]),
  });
  const user = userEvent.setup();
  renderWithProviders(
    <FirewallRulesGrid
      target={{ ruleSet: "node", clusterId: "c1", id: "pve-01" }}
      title="Rules"
      subject="this node's firewall rules"
    />,
    { router: false },
  );

  await user.click(
    await screen.findByRole("button", { name: "Move rule 1 up" }),
  );
  const confirm = await screen.findByRole("alertdialog");
  expect(
    within(confirm).getByRole("heading", {
      name: "Block all inbound traffic to pve-01?",
    }),
  ).toBeInTheDocument();
  expect(api.writes()).toEqual([]);
  await user.click(within(confirm).getByRole("button", { name: "Move it" }));
  await waitFor(() => {
    expect(bodiesOf("PUT", `${nodeRules}/1`)).toEqual([
      { moveto: 0, digest: DIGEST },
    ]);
  });
});

// A node's rules come ahead of the cluster's on the node: unticking the node's
// ACCEPT leaves the cluster's drop-all to cut it off, so it asks first, from
// the row and from the editor the grid opens.
it.each<[string, [string, string][]]>([
  ["in its row", [["checkbox", "Rule 0 on"]]],
  [
    "from Edit",
    [
      ["button", "Edit rule 0"],
      ["checkbox", "Enable"],
      ["button", "Save"],
    ],
  ],
])(
  "asks before unticking a node's rule that shields the cluster's drop-all, %s",
  async (_how, clicks) => {
    grantPermissions("manage:network");
    const nodeRules = "/api/v1/clusters/c1/nodes/pve-01/firewall/rules";
    const api = stubApi({
      [nodeRules]: listOf([
        {
          pos: 0,
          type: "in",
          action: "ACCEPT",
          proto: "tcp",
          dport: "22",
          enable: 1,
          digest: DIGEST,
        },
      ]),
      "/api/v1/clusters/c1/firewall/rules": listOf([
        { pos: 0, type: "in", action: "DROP", enable: 1, digest: DIGEST },
      ]),
      "/api/v1/clusters/c1/firewall/macros": listOf([]),
    });
    const user = userEvent.setup();
    const { queryClient } = renderWithProviders(
      <FirewallRulesGrid
        target={{ ruleSet: "node", clusterId: "c1", id: "pve-01" }}
        title="Rules"
        subject="this node's firewall rules"
      />,
      { router: false },
    );

    await screen.findByRole("checkbox", { name: "Rule 0 on" });
    await waitFor(() => {
      expect(
        queryClient.getQueryData(
          rulesKey({ ruleSet: "cluster", clusterId: "c1", id: "" }),
        ),
      ).toHaveLength(1);
    });
    for (const [role, name] of clicks) {
      await user.click(await screen.findByRole(role, { name }));
    }
    const confirm = await screen.findByRole("alertdialog");
    expect(confirm).toHaveTextContent(
      "the cluster's rule 0, which comes after",
    );
    expect(api.writes()).toEqual([]);
  },
);
