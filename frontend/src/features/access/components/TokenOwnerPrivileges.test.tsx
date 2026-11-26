import { describe, expect, it, vi } from "vitest";
import { screen, waitFor, within } from "@testing-library/react";

import { apiClient } from "@/lib/api-client";
import { createTestQueryClient, renderWithProviders } from "@/test/test-utils";
import { setupUser } from "@/test/user";
import type { AccessCapabilities } from "../api/access-queries";
import { AccessUsersSection } from "./AccessUsersSection";

// Proxmox asks a token for its owner's privileges from access-control 9.2.1,
// which pve-manager 9.2.28 ships with: only then does Regenerate warn that
// Nexara's token lacks them (lib/tokens.test.ts has the version rule).

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

vi.mock("@/hooks/useAuth", () => ({
  useAuth: () => ({ canManage: () => true }),
}));

vi.mock("sonner", async () => (await import("@/test/mocks")).sonnerMock());

const CLUSTER = "cccccccc-0000-0000-0000-000000000009";
const USERS_URL = `/api/v1/clusters/${CLUSTER}/access/users`;
const WARNING =
  "Nexara's token needs Permissions.Modify on / and Realm.AllocateUser on pve for this.";

// Nexara's token without either privilege.
const capabilities: AccessCapabilities = {
  loading: false,
  canModifyUsers: true,
  canModifyRoles: true,
  canModifyACL: true,
  canModifyRealms: true,
  privileges: { "/": { "VM.Audit": true } },
};

describe("Regenerate's owner-privilege warning", () => {
  it.each([
    ["9.2.27", false],
    ["9.2.28", true],
  ])("with a node at %s, warns: %s", async (version, warns) => {
    vi.mocked(apiClient.list).mockImplementation((path: string) =>
      Promise.resolve(
        path === USERS_URL
          ? [{ userid: "alice@pve", enable: true }]
          : path === `${USERS_URL}/alice%40pve/tokens`
            ? [{ userid: "alice@pve", tokenid: "token01", privsep: true }]
            : path === `/api/v1/clusters/${CLUSTER}/nodes`
              ? [{ name: "pve-01", pve_version: `pve-manager/${version}/0123` }]
              : [],
      ),
    );
    const user = setupUser();
    renderWithProviders(
      <AccessUsersSection clusterId={CLUSTER} capabilities={capabilities} />,
      { client: createTestQueryClient(), router: false },
    );
    await user.click(await screen.findByText("alice@pve"));
    await user.click(
      await screen.findByRole("button", { name: "Regenerate token01" }),
    );
    const ask = await screen.findByRole("alertdialog", {
      name: "Regenerate alice@pve!token01?",
    });

    // Until the nodes are read nothing is known to be older, so it waits.
    await waitFor(() => {
      expect(within(ask).queryByText(WARNING) !== null).toBe(warns);
    });
  });
});
