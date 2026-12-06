import { beforeEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import { ApiClientError, apiClient } from "@/lib/api-client";
import { grantPermissions } from "@/test/permissions";
import { renderWithProviders } from "@/test/test-utils";
import { setupUser } from "@/test/user";
import { REALM_CLUSTER } from "@/test/access-realms";
import { RealmSyncJobsPanel } from "./RealmSyncJobsPanel";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);
vi.mock("sonner", async () => (await import("@/test/mocks")).sonnerMock());

const SYNC = `/api/v1/clusters/${REALM_CLUSTER}/access/domains/realm01/sync`;

beforeEach(() => {
  vi.resetAllMocks();
  grantPermissions("view:access", "manage:access");
  vi.mocked(apiClient.list).mockResolvedValue([
    {
      id: "job01",
      enabled: true,
      realm: "realm01",
      schedule: "daily",
      scope: "users",
      "enable-new": false,
      "remove-vanished": "acl;entry",
      comment: "nightly",
    },
  ]);
  vi.mocked(apiClient.post).mockResolvedValue({ upid: "UPID:pve-01:1" });
});

describe("a realm sync job's Run Now", () => {
  it("confirms a removal, sends the job's own options, and the guard's 409 asks for the override", async () => {
    vi.mocked(apiClient.post).mockRejectedValueOnce(
      new ApiClientError(409, {
        error: "self_credential_conflict",
        message: "This change touches the permissions of token nexara@pve!api",
      }),
    );
    const user = setupUser();
    renderWithProviders(<RealmSyncJobsPanel clusterId={REALM_CLUSTER} />, {
      router: false,
    });
    await user.click(
      await screen.findByRole("button", { name: "Run job job01 now" }),
    );
    // A job that removes asks first.
    await user.click(await screen.findByRole("button", { name: "Sync" }));
    expect(
      await screen.findByText(/touches the permissions of token/),
    ).toBeInTheDocument();
    await user.type(screen.getByLabelText("Confirmation text"), "realm01");
    await user.click(screen.getByRole("button", { name: "Sync and remove" }));
    await waitFor(() => {
      expect(apiClient.post).toHaveBeenLastCalledWith(`${SYNC}?force=true`, {
        scope: "users",
        enable_new: false,
        remove_vanished: "acl;entry",
        dry_run: false,
      });
    });
  });

  it("sends no enable_new for a job that names none", async () => {
    vi.mocked(apiClient.list).mockResolvedValue([
      {
        id: "job02",
        enabled: true,
        realm: "realm01",
        schedule: "daily",
        scope: "both",
      },
    ]);
    const user = setupUser();
    renderWithProviders(<RealmSyncJobsPanel clusterId={REALM_CLUSTER} />, {
      router: false,
    });
    await user.click(
      await screen.findByRole("button", { name: "Run job job02 now" }),
    );
    await waitFor(() => {
      expect(apiClient.post).toHaveBeenCalledWith(SYNC, {
        scope: "both",
        remove_vanished: "none",
        dry_run: false,
      });
    });
  });
});
