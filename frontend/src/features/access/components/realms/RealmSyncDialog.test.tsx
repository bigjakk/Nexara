import { beforeEach, describe, expect, it, vi } from "vitest";
import { act, screen, waitFor } from "@testing-library/react";
import { renderWithProviders } from "@/test/test-utils";
import { setupUser } from "@/test/user";
import { grantPermissions } from "@/test/permissions";
import { ApiClientError, apiClient } from "@/lib/api-client";
import { useTaskLogStore } from "@/stores/task-log-store";
import { AccessRealmsSection } from "../AccessRealmsSection";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);
vi.mock("sonner", async () => (await import("@/test/mocks")).sonnerMock());

const CLUSTER = "cccccccc-0000-0000-0000-000000000009";
const SYNC = `/api/v1/clusters/${CLUSTER}/access/domains/realm01/sync`;

beforeEach(() => {
  vi.resetAllMocks();
  useTaskLogStore.setState({ focusedTask: null });
  grantPermissions("view:access", "manage:access");
  vi.mocked(apiClient.list).mockResolvedValue([
    { realm: "realm01", type: "ldap" },
    { realm: "pam", type: "pam" },
  ]);
  vi.mocked(apiClient.get).mockResolvedValue({
    realm: "realm01",
    type: "ldap",
    "sync-defaults-options": "scope=users,remove-vanished=acl",
  });
  vi.mocked(apiClient.post).mockResolvedValue({ upid: "UPID:pve-01:1" });
});

async function openSync() {
  const user = setupUser();
  renderWithProviders(<AccessRealmsSection clusterId={CLUSTER} />, {
    router: false,
  });
  await user.click(await screen.findByRole("button", { name: "Sync realm01" }));
  await waitFor(() => {
    expect(screen.getByLabelText("ACL")).toBeChecked();
  });
  return user;
}

describe("a realm's Sync", () => {
  it("is offered on LDAP and AD realms only, and Preview sends a dry run with the defaults", async () => {
    const user = await openSync();
    expect(
      screen.queryByRole("button", { name: "Sync pam" }),
    ).not.toBeInTheDocument();
    await user.click(screen.getByLabelText("Entry"));
    await user.click(screen.getByRole("button", { name: "Preview" }));
    await waitFor(() => {
      expect(apiClient.post).toHaveBeenCalledWith(SYNC, {
        scope: "users",
        enable_new: true,
        remove_vanished: "acl;entry",
        dry_run: true,
      });
    });
    expect(useTaskLogStore.getState().focusedTask?.upid).toBe("UPID:pve-01:1");
    // The window waits behind the preview's task and returns with its choices.
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    act(() => {
      useTaskLogStore.getState().setFocusedTask(null);
    });
    expect(await screen.findByLabelText("Entry")).toBeChecked();
  });

  it("a sync that removes confirms first, and the guard's 409 asks for the override", async () => {
    vi.mocked(apiClient.post).mockRejectedValueOnce(
      new ApiClientError(409, {
        error: "self_credential_conflict",
        message: "This change touches the permissions of token nexara@pve!api",
      }),
    );
    const user = await openSync();
    await user.click(screen.getByRole("button", { name: "Sync" }));
    await user.click(await screen.findByRole("button", { name: "Sync" }));
    expect(
      await screen.findByText(/touches the permissions of token/),
    ).toBeInTheDocument();
    await user.type(screen.getByLabelText("Confirmation text"), "realm01");
    await user.click(screen.getByRole("button", { name: "Sync and remove" }));
    await waitFor(() => {
      expect(apiClient.post).toHaveBeenLastCalledWith(
        `${SYNC}?force=true`,
        expect.objectContaining({ remove_vanished: "acl", dry_run: false }),
      );
    });
  });
});
