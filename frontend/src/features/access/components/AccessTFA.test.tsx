import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor, within } from "@testing-library/react";

import { apiClient } from "@/lib/api-client";
import {
  renderOnAppClient,
  signIn,
  signOutForGood,
} from "@/test/save-outcome-kit";
import { setupUser } from "@/test/user";
import type { AccessCapabilities } from "../api/access-queries";
import { AccessTFASection } from "./AccessTFASection";
import { AccessUsersSection } from "./AccessUsersSection";

// The Two factor view lists what Proxmox shows Nexara's token and has no
// buttons; Unlock TFA appears on a locked user, asks Proxmox's question first
// and then sends the PUT.

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);
vi.mock("@/hooks/useAuth", () => ({
  useAuth: () => ({ canManage: () => true }),
}));
vi.mock("sonner", async () => (await import("@/test/mocks")).sonnerMock());

const mockedList = vi.mocked(apiClient.list);
const mockedGet = vi.mocked(apiClient.get);
const mockedPut = vi.mocked(apiClient.put);

const CLUSTER = "cccccccc-0000-0000-0000-00000000000a";
const ACCESS = `/api/v1/clusters/${CLUSTER}/access`;

const capabilities: AccessCapabilities = {
  loading: false,
  canModifyUsers: true,
  canModifyRoles: true,
  canModifyACL: true,
  canModifyRealms: true,
};

beforeEach(() => {
  vi.resetAllMocks();
  signIn();
  mockedGet.mockResolvedValue({ pve_version: "9.2" });
  mockedPut.mockResolvedValue({ was_locked: true });
  mockedList.mockImplementation((path: string) => {
    if (path === `${ACCESS}/tfa`) {
      return Promise.resolve([
        {
          userid: "alice@pve",
          entries: [
            {
              id: "t1",
              type: "totp",
              description: "phone",
              created: 1700000000,
              enable: true,
            },
            {
              id: "r1",
              type: "recovery",
              description: "",
              created: 1700000001,
              enable: false,
            },
          ],
          "totp-locked": true,
          "tfa-locked-until": 0,
        },
      ]);
    }
    if (path === `${ACCESS}/users`) {
      return Promise.resolve([
        { userid: "alice@pve", has_keys: true, "totp-locked": true },
        { userid: "bob@pve", has_keys: true },
      ]);
    }
    return Promise.resolve([]);
  });
});

afterEach(() => {
  signOutForGood();
});

describe("second factors", () => {
  it("lists each entry by Proxmox's type name, with no buttons", async () => {
    renderOnAppClient(
      <AccessTFASection
        clusterId={CLUSTER}
        capabilities={{ ...capabilities, privileges: {} }}
      />,
    );
    expect(
      await screen.findByText(/lists only the second factors/),
    ).toBeVisible();
    expect(await screen.findByText("TOTP")).toBeVisible();
    expect(screen.getByText("Recovery Keys")).toBeVisible();
    expect(screen.getByText("phone")).toBeVisible();
    expect(screen.queryByRole("button")).toBeNull();
    // Proxmox's Enabled column reads Locked on the TOTP entry of a user whose TOTP is locked.
    const totp = screen.getByRole("row", { name: /phone/ });
    expect(within(totp).getByText("Locked")).toBeVisible();
    const recovery = screen.getByRole("row", { name: /Recovery Keys/ });
    expect(within(recovery).getByText("No")).toBeVisible();
  });

  it("unlocks a locked user after Proxmox's confirmation, and only a locked one", async () => {
    const user = setupUser();
    renderOnAppClient(
      <AccessUsersSection clusterId={CLUSTER} capabilities={capabilities} />,
    );
    const unlockAlice = await screen.findByRole("button", {
      name: "Unlock TFA for alice@pve",
    });
    expect(
      screen.queryByRole("button", { name: "Unlock TFA for bob@pve" }),
    ).toBeNull();
    await user.click(unlockAlice);
    expect(mockedPut).not.toHaveBeenCalled();
    const ask = await screen.findByRole("alertdialog", {
      name: "Unlock TFA authentication for alice@pve",
    });
    await user.click(within(ask).getByRole("button", { name: "Unlock TFA" }));
    await waitFor(() => {
      expect(mockedPut).toHaveBeenCalledWith(
        `${ACCESS}/users/alice%40pve/unlock-tfa`,
        {},
      );
    });
  });
});
