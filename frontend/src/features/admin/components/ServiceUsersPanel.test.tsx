import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { apiClient } from "@/lib/api-client";
import { renderWithProviders } from "@/test/test-utils";
import type { APIKeyResponse, UserListItem } from "@/types/api";
import { ServiceUsersPanel } from "./ServiceUsersPanel";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

const bot: UserListItem = {
  id: "u1",
  email: "backup-bot",
  display_name: "backup-bot",
  role: "user",
  roles: ["Viewer"],
  is_active: true,
  auth_source: "service",
  totp_enabled: false,
  api_key_count: 0,
  created_at: "2026-01-01T00:00:00Z",
  updated_at: "2026-01-01T00:00:00Z",
};

let keys: APIKeyResponse[] = [];

beforeEach(() => {
  keys = [];
  vi.mocked(apiClient.list).mockImplementation(() => Promise.resolve(keys));
  vi.mocked(apiClient.post).mockImplementation((path: string) => {
    if (path === "/api/v1/service-users") return Promise.resolve(bot);
    const key = {
      id: "k1",
      name: "deploy01",
      key_prefix: "nxra_0000",
      expires_at: null,
      last_used_at: null,
      last_used_ip: null,
      is_revoked: false,
      created_at: "2026-01-01T00:00:00Z",
    };
    keys = [key];
    return Promise.resolve({ ...key, key: "nxra_0000example" });
  });
  vi.mocked(apiClient.delete).mockImplementation(() => {
    keys = keys.map((k) => ({ ...k, is_revoked: true }));
    return Promise.resolve(undefined);
  });
});

afterEach(() => {
  vi.clearAllMocks();
});

describe("ServiceUsersPanel", () => {
  // A service user can do nothing without a key, and the key is shown once.
  it("goes from creating a service user to its first key, and revokes it", async () => {
    const user = userEvent.setup();
    renderWithProviders(
      <ServiceUsersPanel
        users={[]}
        canManageRoles
        onManageRoles={vi.fn()}
        onDelete={vi.fn()}
      />,
    );
    await user.click(
      screen.getByRole("button", { name: "Create service user" }),
    );
    const form = await screen.findByRole("dialog");
    const submit = within(form).getByRole("button", {
      name: "Create service user",
    });
    await user.type(within(form).getByLabelText("Name"), "Backup-Bot@");
    expect(submit).toBeDisabled();
    await user.type(within(form).getByLabelText("Name"), "{Backspace}");
    await user.click(submit);
    expect(apiClient.post).toHaveBeenCalledWith("/api/v1/service-users", {
      name: "backup-bot",
      rbac_role: "viewer",
    });

    const list = await screen.findByRole("dialog", {
      name: "API keys of backup-bot",
    });
    await user.click(
      within(list).getByRole("button", { name: "Create API key" }),
    );
    const keyForm = await screen.findByRole("dialog", {
      name: "Create API key",
    });
    await user.type(within(keyForm).getByLabelText("Name"), "deploy01");
    await user.click(
      within(keyForm).getByRole("button", { name: "Create key" }),
    );
    const created = await screen.findByRole("dialog", {
      name: "API key created",
    });
    expect(within(created).getByLabelText("API key")).toHaveValue(
      "nxra_0000example",
    );
    expect(apiClient.post).toHaveBeenLastCalledWith(
      "/api/v1/service-users/u1/api-keys",
      { name: "deploy01", expires_in: undefined },
    );
    await user.click(within(created).getByRole("button", { name: "Done" }));

    await user.click(await screen.findByRole("button", { name: "Revoke" }));
    await user.click(
      within(await screen.findByRole("alertdialog")).getByRole("button", {
        name: "Revoke key",
      }),
    );
    expect(apiClient.delete).toHaveBeenCalledWith("/api/v1/admin/api-keys/k1");
    await waitFor(() => {
      expect(
        screen.getByRole("button", { name: "Show revoked (1)" }),
      ).toBeVisible();
    });
  });
});
