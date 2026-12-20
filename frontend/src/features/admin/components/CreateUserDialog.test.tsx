import { afterEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { renderWithProviders } from "@/test/test-utils";
import { bodiesOf, stubApi } from "@/test/fetch-stub";
import { CreateUserDialog } from "./CreateUserDialog";

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("CreateUserDialog", () => {
  // A portal customer needs no role, and Viewer reads every cluster, guest and user.
  it("creates the account with no role when No role is chosen", async () => {
    stubApi({}, { "POST /api/v1/auth/register": { id: "u1" } });
    renderWithProviders(<CreateUserDialog open onOpenChange={vi.fn()} />);
    const user = userEvent.setup();
    await user.type(screen.getByLabelText("Email"), "carol@example.com");
    await user.type(screen.getByLabelText("Password"), "secret-01");
    await user.click(screen.getByRole("combobox", { name: "Role" }));
    await user.click(
      await screen.findByRole("option", { name: "No role (portal only)" }),
    );
    await user.click(screen.getByRole("button", { name: "Create user" }));
    await waitFor(() => {
      expect(bodiesOf("POST", "/api/v1/auth/register")).toEqual([
        {
          email: "carol@example.com",
          password: "secret-01",
          rbac_role: "none",
        },
      ]);
    });
  });
});
