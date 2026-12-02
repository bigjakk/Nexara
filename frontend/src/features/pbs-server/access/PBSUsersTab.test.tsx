import { beforeEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { renderWithProviders } from "@/test/test-utils";
import { grantPermissions } from "@/test/permissions";
import { apiClient } from "@/lib/api-client";
import { PBSUsersTab } from "./PBSUsersTab";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);
vi.mock("sonner", async () => (await import("@/test/mocks")).sonnerMock());

const SERVER = {
  id: "p1",
  name: "pbs01",
  api_url: "https://192.0.2.20:8007",
  token_id: "nexara@pbs!token01",
  tls_fingerprint: "",
  cluster_id: null,
  created_at: "",
  updated_at: "",
};

const LOCKED_USER = {
  userid: "alice@pbs",
  firstname: "Al",
  "totp-locked": true,
};

function mount(users: unknown[]) {
  grantPermissions("view:pbs", "manage:pbs", "manage:access", "delete:pbs");
  vi.mocked(apiClient.list).mockImplementation((path: unknown) => {
    const p = String(path);
    if (p === "/api/v1/pbs-servers") return Promise.resolve([SERVER]);
    if (p.includes("/access/domains"))
      return Promise.resolve([
        { realm: "pbs", type: "pbs" },
        { realm: "pam", type: "pam" },
      ]);
    return Promise.resolve(users);
  });
  vi.mocked(apiClient.post).mockResolvedValue({ status: "created" });
  vi.mocked(apiClient.put).mockResolvedValue({ was_locked: true });
  renderWithProviders(<PBSUsersTab pbsId="p1" />);
}

beforeEach(() => {
  vi.clearAllMocks();
});

describe("PBSUsersTab", () => {
  it("adds a user with the dialog's fields, the password only in the request", async () => {
    const user = userEvent.setup();
    mount([LOCKED_USER]);

    await user.click(await screen.findByRole("button", { name: "Add" }));
    await user.type(screen.getByLabelText("User name"), "bob");
    await user.type(screen.getByLabelText("Password"), "pw-sentinel-0001");
    await user.type(screen.getByLabelText("Confirm password"), "pw-sentinel-0001");
    await user.type(screen.getByLabelText("Comment"), "c1");
    await user.click(screen.getByRole("button", { name: "Add", hidden: false }));

    await waitFor(() => {
      expect(apiClient.post).toHaveBeenCalledWith(
        "/api/v1/pbs-servers/p1/access/users",
        {
          userid: "bob@pbs",
          password: "pw-sentinel-0001",
          comment: "c1",
        },
      );
    });
  });

  it("unlocks TFA only after the confirm, and lists the user as locked", async () => {
    const user = userEvent.setup();
    mount([LOCKED_USER]);

    expect(await screen.findByText("Locked")).toBeInTheDocument();
    await user.click(
      screen.getByRole("button", { name: "Unlock TFA alice@pbs" }),
    );
    expect(apiClient.put).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: "Unlock TFA" }));

    await waitFor(() => {
      expect(apiClient.put).toHaveBeenCalledWith(
        "/api/v1/pbs-servers/p1/access/users/alice%40pbs/unlock-tfa",
      );
    });
  });

  it("says PBS lists only the token's own user when that is all it lists", async () => {
    mount([{ userid: "nexara@pbs" }]);

    expect(
      await screen.findByText(/lacks Sys\.Audit on \/access\/users/),
    ).toBeInTheDocument();
  });
});
