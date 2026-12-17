import { beforeEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { ApiClientError, apiClient } from "@/lib/api-client";
import { renderWithProviders } from "@/test/test-utils";
import type { UserListItem } from "@/types/api";
import { DeleteUserDialog } from "./DeleteUserDialog";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);
vi.mock("sonner", async () => (await import("@/test/mocks")).sonnerMock());

const owner: UserListItem = {
  id: "owner-id",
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

const ownsMachines = (details: Record<string, unknown>) =>
  new ApiClientError(422, {
    error: "owns_machines",
    message: "This account owns portal machines",
    details: {
      machines: [
        { id: "m1", name: "linux01", cluster_name: "cluster01", vmid: 101 },
      ],
      ...details,
    },
  });

const sentPaths = () =>
  vi.mocked(apiClient.delete).mock.calls.map(([path]) => String(path));

beforeEach(() => {
  vi.resetAllMocks();
});

// The refusal's machines are shown, and the delete goes again with its confirm value.
describe("DeleteUserDialog", () => {
  it("lists an owner's machines and detaches them with the account", async () => {
    vi.mocked(apiClient.delete)
      .mockRejectedValueOnce(ownsMachines({ hidden: false, confirm: "abc123" }))
      .mockResolvedValueOnce(undefined);
    const onClose = vi.fn();
    const user = userEvent.setup();
    renderWithProviders(<DeleteUserDialog user={owner} onClose={onClose} />);

    await user.click(screen.getByRole("button", { name: "Delete user" }));
    expect(await screen.findByText("linux01")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Detach and delete" }));

    await waitFor(() => {
      expect(onClose).toHaveBeenCalledOnce();
    });
    expect(sentPaths()).toEqual([
      "/api/v1/users/owner-id",
      "/api/v1/users/owner-id?detach_machines=abc123",
    ]);
  });

  // The second click of a double-click lands where Detach and delete appears.
  it("takes a double-click on Delete user as one click, and detaches nothing", async () => {
    vi.mocked(apiClient.delete).mockRejectedValue(
      ownsMachines({ hidden: false, confirm: "abc123" }),
    );
    const user = userEvent.setup();
    renderWithProviders(<DeleteUserDialog user={owner} onClose={vi.fn()} />);

    await user.dblClick(screen.getByRole("button", { name: "Delete user" }));
    expect(await screen.findByText("linux01")).toBeInTheDocument();
    expect(sentPaths()).toEqual(["/api/v1/users/owner-id"]);
  });

  it.each([
    [
      "some",
      [{ id: "m1", name: "linux01", cluster_name: "cluster01", vmid: 101 }],
      /also owns machines you cannot manage/,
    ],
    ["all", [], /owns portal machines you cannot manage/],
  ])(
    "offers no detach when %s of an account's machines are ones the caller cannot manage",
    async (_case, machines, text) => {
      vi.mocked(apiClient.delete).mockRejectedValueOnce(
        ownsMachines({ machines, hidden: true }),
      );
      const user = userEvent.setup();
      renderWithProviders(<DeleteUserDialog user={owner} onClose={vi.fn()} />);

      await user.click(screen.getByRole("button", { name: "Delete user" }));
      expect(await screen.findByText(text)).toBeInTheDocument();
      expect(
        screen.getByRole("button", { name: "Detach and delete" }),
      ).toBeDisabled();
    },
  );
});
