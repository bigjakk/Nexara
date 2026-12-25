import { afterEach, describe, it, expect, vi } from "vitest";
import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { renderWithProviders } from "@/test/test-utils";
import type { UserListItem } from "@/types/api";
import { useAuthStore } from "@/stores/auth-store";
import { grantScopedPermissions } from "@/test/permissions";
import { UsersPage } from "./UsersPage";

const account = (
  email: string,
  source: "oidc" | "ldap" | "service",
  linked: boolean,
): UserListItem => ({
  id: email,
  email,
  display_name: "",
  role: "user",
  roles: [],
  is_active: true,
  auth_source: source,
  totp_enabled: false,
  ...(source === "oidc"
    ? { sso_linked: linked }
    : source === "ldap"
      ? { directory_linked: linked }
      : { api_key_count: 2 }),
  created_at: "",
  updated_at: "",
});

const resetSSOLink = { mutate: vi.fn(), isPending: false };
const resetDirectoryLink = { mutate: vi.fn(), isPending: false };
const mutation = { mutate: vi.fn(), isPending: false };
vi.mock("../api/rbac-queries", () => ({
  useUsers: () => ({
    data: [
      account("alice@example.com", "oidc", true),
      account("carol@example.com", "oidc", false),
      {
        ...account("dave@example.com", "ldap", true),
        portal_machines: 2,
      },
      account("erin@example.com", "ldap", false),
      account("backup-bot", "service", false),
    ],
    isLoading: false,
  }),
  useUpdateUser: () => mutation,
  useDeleteUser: () => mutation,
  useResetSSOLink: () => resetSSOLink,
  useResetDirectoryLink: () => resetDirectoryLink,
  useRoles: () => ({ data: [] }),
  useCreateUser: () => ({ mutateAsync: vi.fn(), isPending: false }),
}));
vi.mock("@/features/settings/api/totp-queries", () => ({
  useAdminResetTOTP: () => mutation,
}));

describe("UsersPage", () => {
  afterEach(() => {
    useAuthStore.setState({
      user: null,
      permissions: [],
      globalPermissions: [],
    });
  });

  // Assigning and revoking a role take manage:role install-wide, which the
  // page's own manage:user guard does not give.
  it.each<[string, string[], number]>([
    ["on a cluster only", ["manage:user"], 0],
    ["install-wide", ["manage:user", "manage:role"], 5],
  ])(
    "with manage:role %s (install-wide: %j) offers Manage roles on %i rows",
    (_scope, globalPermissions, rows) => {
      grantScopedPermissions({
        installWide: globalPermissions,
        onCluster: ["manage:user", "manage:role"],
      });
      renderWithProviders(<UsersPage />);
      expect(
        screen.queryAllByRole("button", { name: "Manage roles" }),
      ).toHaveLength(rows);
    },
  );

  // It has no address, second factor or sign-in to show or edit.
  it("lists a service user apart from the people, with its keys", () => {
    renderWithProviders(<UsersPage />);
    expect(screen.getByText(/^4 accounts/)).toBeVisible();
    const panel = within(screen.getByRole("region", { name: "Service users" }));
    expect(panel.getByText("backup-bot")).toBeVisible();
    expect(panel.getByRole("cell", { name: "2" })).toBeVisible();
    expect(
      panel.getByRole("button", { name: "API keys of backup-bot" }),
    ).toBeVisible();
    expect(panel.queryByText("erin@example.com")).toBeNull();
    expect(
      screen.queryByRole("button", { name: "Edit backup-bot" }),
    ).toBeNull();
  });

  it("marks only an account with portal machines", () => {
    renderWithProviders(<UsersPage />);
    const row = (email: string) =>
      within(screen.getByText(email).closest("tr") as HTMLElement);
    expect(row("dave@example.com").getByText("Portal")).toBeVisible();
    expect(row("erin@example.com").queryByText("Portal")).toBeNull();
  });

  // Each reset is offered for a linked account of its source only, and confirms first.
  it.each([
    ["Reset SSO link", "alice@example.com", "carol@example.com", resetSSOLink],
    [
      "Reset directory link",
      "dave@example.com",
      "erin@example.com",
      resetDirectoryLink,
    ],
  ])(
    "offers %s only for a linked account, after a confirm",
    async (item, linked, unlinked, reset) => {
      const user = userEvent.setup();
      const confirm = vi.spyOn(window, "confirm").mockReturnValue(true);
      renderWithProviders(<UsersPage />);

      await user.click(
        screen.getByRole("button", { name: `More actions for ${unlinked}` }),
      );
      expect(screen.queryByRole("menuitem", { name: item })).toBeNull();
      await user.keyboard("{Escape}");

      await user.click(
        screen.getByRole("button", { name: `More actions for ${linked}` }),
      );
      await user.click(screen.getByRole("menuitem", { name: item }));
      expect(confirm).toHaveBeenCalledOnce();
      expect(reset.mutate).toHaveBeenCalledWith(linked);
      confirm.mockRestore();
    },
  );

  // Each of these is refused on your own account; the row offered them all.
  it("offers no reset, delete or deactivation on your own row", () => {
    useAuthStore.setState({
      user: {
        id: "alice@example.com",
        email: "alice@example.com",
        display_name: "",
        role: "admin",
      },
    });
    renderWithProviders(<UsersPage />);
    expect(
      screen.queryByRole("button", {
        name: "More actions for alice@example.com",
      }),
    ).toBeNull();
    expect(
      screen.getByRole("switch", { name: "alice@example.com is active" }),
    ).toBeDisabled();
    expect(
      screen.getByRole("button", {
        name: "More actions for carol@example.com",
      }),
    ).toBeInTheDocument();
  });
});
