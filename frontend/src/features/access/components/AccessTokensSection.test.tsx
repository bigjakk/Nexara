import { beforeEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor, within } from "@testing-library/react";

import { apiClient } from "@/lib/api-client";
import { createTestQueryClient, renderWithProviders } from "@/test/test-utils";
import { fill, setupUser } from "@/test/user";
import type { AccessCapabilities } from "../api/access-queries";
import { AccessTokensSection } from "./AccessTokensSection";

// Proxmox's API Tokens view (TokenView.js): every user's tokens in one table,
// from the users list's tokens (full=1), each acted on by its full id.

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

vi.mock("@/hooks/useAuth", () => ({
  useAuth: () => ({ canManage: () => true }),
}));

vi.mock("sonner", async () => (await import("@/test/mocks")).sonnerMock());

const CLUSTER = "cccccccc-0000-0000-0000-000000000008";
const USERS_URL = `/api/v1/clusters/${CLUSTER}/access/users`;

const capabilities: AccessCapabilities = {
  loading: false,
  canModifyUsers: true,
  canModifyRoles: true,
  canModifyACL: true,
  canModifyRealms: true,
};

beforeEach(() => {
  vi.resetAllMocks();
  vi.mocked(apiClient.list).mockImplementation((path: string) =>
    Promise.resolve(
      path === USERS_URL
        ? [
            {
              userid: "alice@pve",
              tokens: [{ tokenid: "token01", privsep: true }],
            },
            {
              userid: "nexara@pve",
              tokens: [{ tokenid: "token01", privsep: false }],
            },
          ]
        : [],
    ),
  );
  vi.mocked(apiClient.delete).mockResolvedValue(undefined);
});

describe("the API tokens section", () => {
  it("lists every user's tokens and acts on the one picked", async () => {
    const user = setupUser();
    renderWithProviders(
      <AccessTokensSection clusterId={CLUSTER} capabilities={capabilities} />,
      { client: createTestQueryClient(), router: false },
    );

    expect(
      await screen.findByRole("button", { name: "Revoke alice@pve!token01" }),
    ).toBeInTheDocument();
    await user.click(
      screen.getByRole("button", { name: "Revoke nexara@pve!token01" }),
    );
    const ask = await screen.findByRole("alertdialog", {
      name: "Revoke nexara@pve!token01?",
    });
    await user.click(within(ask).getByRole("button", { name: "Revoke token" }));

    await waitFor(() => {
      expect(vi.mocked(apiClient.delete).mock.calls).toEqual([
        [`${USERS_URL}/nexara%40pve/tokens/token01`],
      ]);
    });
  });

  // Proxmox's dialog starts at the caller; Nexara has no PVE user of its own
  // to start at, so no user is picked and none is taken for granted.
  it("starts Create with no user picked, and makes the token for the one picked", async () => {
    vi.mocked(apiClient.post).mockResolvedValue({
      "full-tokenid": "nexara@pve!token02",
      value: "",
    });
    const user = setupUser();
    renderWithProviders(
      <AccessTokensSection clusterId={CLUSTER} capabilities={capabilities} />,
      { client: createTestQueryClient(), router: false },
    );

    // The list has been read, so every user is there to be taken by default.
    await screen.findByRole("button", { name: "Revoke nexara@pve!token01" });
    await user.click(screen.getByRole("button", { name: "Create token" }));
    const dialog = await screen.findByRole("dialog", {
      name: "Create API token",
    });
    const owner = await within(dialog).findByLabelText("User");
    expect(owner).toHaveValue("");
    fill(within(dialog).getByLabelText("Token ID"), "token02");
    expect(
      within(dialog).getByRole("button", { name: "Create" }),
    ).toBeDisabled();
    fill(owner, "nexara@pve");
    await user.click(within(dialog).getByRole("button", { name: "Create" }));

    await waitFor(() => {
      expect(vi.mocked(apiClient.post).mock.calls).toEqual([
        [`${USERS_URL}/nexara%40pve/tokens/token02`, { privsep: true }],
      ]);
    });
  });
});
