import { afterEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { renderWithProviders } from "@/test/test-utils";
import { grantPermissions } from "@/test/permissions";
import { useAuthStore } from "@/stores/auth-store";
import type { UserListItem } from "@/types/api";
import { EditUserDialog } from "./EditUserDialog";

const api = vi.hoisted(() => ({ put: vi.fn() }));
vi.mock("@/lib/api-client", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/lib/api-client")>()),
  apiClient: api,
}));

const account: UserListItem = {
  id: "u1",
  email: "alice@example.com",
  display_name: "",
  role: "user",
  roles: [],
  is_active: true,
  auth_source: "local",
  totp_enabled: false,
  created_at: "",
  updated_at: "",
};

describe("EditUserDialog", () => {
  afterEach(() => {
    useAuthStore.setState({ permissions: [], globalPermissions: [] });
  });

  it("warns before saving a new address and shows a refusal on the field", async () => {
    const user = userEvent.setup();
    grantPermissions("manage:user");
    api.put.mockRejectedValue(
      new Error("Another account has this email address."),
    );
    renderWithProviders(<EditUserDialog user={account} onClose={vi.fn()} />);
    const field = screen.getByRole("textbox", { name: "Email" });
    expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();

    await user.clear(field);
    await user.type(field, "bob@example.com");
    expect(screen.getByText(/any password link sent before/)).toBeVisible();
    await user.click(screen.getByRole("button", { name: "Save" }));

    expect(api.put).toHaveBeenCalledWith("/api/v1/users/u1", {
      email: "bob@example.com",
    });
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "Another account has this email address.",
    );
    expect(field).toHaveAttribute("aria-invalid", "true");
  });

  it("signs you out after you change your own address", async () => {
    const user = userEvent.setup();
    const clearAuth = vi.fn();
    useAuthStore.setState({
      user: { id: "u1", email: account.email, display_name: "", role: "admin" },
      clearAuth,
    });
    api.put.mockResolvedValue(account);
    renderWithProviders(<EditUserDialog user={account} onClose={vi.fn()} />);
    const field = screen.getByRole("textbox", { name: "Email" });
    await user.clear(field);
    await user.type(field, "alice2@example.com");
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => {
      expect(clearAuth).toHaveBeenCalledWith({
        byUser: true,
        notice: "emailChanged",
        announce: true,
      });
    });
  });

  it.each<[string, Partial<UserListItem>, RegExp]>([
    ["directory account", { auth_source: "ldap" }, /provider sets/],
    ["account with a role", { roles: ["Viewer"] }, /manage roles/],
    ["portal account", { portal_machines: 1 }, /manage the portal/],
  ])("is read-only with a reason for a %s", (_name, over, reason) => {
    grantPermissions("manage:user");
    renderWithProviders(
      <EditUserDialog user={{ ...account, ...over }} onClose={vi.fn()} />,
    );
    expect(screen.getByRole("textbox", { name: "Email" })).toHaveAttribute(
      "readonly",
    );
    expect(screen.getByText(reason)).toBeVisible();
  });
});
