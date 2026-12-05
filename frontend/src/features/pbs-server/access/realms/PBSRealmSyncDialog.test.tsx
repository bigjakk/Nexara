import { beforeEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { renderWithProviders } from "@/test/test-utils";
import { grantPermissions } from "@/test/permissions";
import { apiClient } from "@/lib/api-client";
import { PBSRealmSyncDialog } from "./PBSRealmSyncDialog";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);
vi.mock("sonner", async () => (await import("@/test/mocks")).sonnerMock());
// The task view is PBS's task dialog's own; the sync only has to open it.
vi.mock("@/features/backup/components/PBSTaskDialog", () => ({
  PBSTaskDialog: ({ upid }: { upid: string | null }) =>
    upid === null ? null : <p>task {upid}</p>,
}));

beforeEach(() => {
  vi.clearAllMocks();
});

describe("PBSRealmSyncDialog", () => {
  it("Preview posts a dry run with the ticked boxes joined by a semicolon", async () => {
    const user = userEvent.setup();
    grantPermissions("view:pbs", "manage:pbs", "manage:access", "delete:pbs");
    vi.mocked(apiClient.get).mockResolvedValue({
      realm: "realm02",
      type: "ldap",
      server1: "192.0.2.60",
      "sync-defaults-options": "enable-new=0,remove-vanished=acl",
      save_token: "v1.token01",
    });
    vi.mocked(apiClient.post).mockResolvedValue({ upid: "UPID:pbs-01:1" });
    renderWithProviders(
      <PBSRealmSyncDialog
        pbsId="p1"
        kind="ldap"
        realm="realm02"
        onClose={vi.fn()}
      />,
    );

    const entry = await screen.findByLabelText(
      "Remove vanished user and group entries.",
    );
    await waitFor(() => {
      expect(
        screen.getByLabelText("Remove ACLs of vanished users and groups."),
      ).toBeChecked();
    });
    await user.click(entry);
    await user.click(screen.getByRole("button", { name: "Preview" }));

    await waitFor(() => {
      expect(apiClient.post).toHaveBeenCalledWith(
        "/api/v1/pbs-servers/p1/access/domains/ldap/realm02/sync",
        {
          "dry-run": true,
          "enable-new": false,
          "remove-vanished": "acl;entry",
        },
      );
    });
    expect(await screen.findByText("task UPID:pbs-01:1")).toBeInTheDocument();
  });

  it("a sync that names none confirms first when the realm's defaults remove", async () => {
    const user = userEvent.setup();
    grantPermissions("view:pbs", "manage:pbs", "manage:access", "delete:pbs");
    vi.mocked(apiClient.get).mockResolvedValue({
      realm: "realm02",
      type: "ldap",
      server1: "192.0.2.60",
      "sync-defaults-options": "remove-vanished=entry",
      save_token: "v1.token01",
    });
    renderWithProviders(
      <PBSRealmSyncDialog
        pbsId="p1"
        kind="ldap"
        realm="realm02"
        onClose={vi.fn()}
      />,
    );
    const entry = await screen.findByLabelText(
      "Remove vanished user and group entries.",
    );
    await waitFor(() => {
      expect(entry).toBeChecked();
    });
    await user.click(entry);
    await user.click(screen.getByRole("button", { name: "Sync" }));

    expect(
      await screen.findByText(/Sync realm02 and remove\?/),
    ).toBeInTheDocument();
    expect(apiClient.post).not.toHaveBeenCalled();
  });
});
