import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClientProvider } from "@tanstack/react-query";
import { createMemoryRouter, RouterProvider } from "react-router-dom";
import { clearTokens } from "@/lib/api-client";
import {
  ADMIN,
  authResponse,
  installFakeServer,
  json,
} from "@/test/fake-server";
import { createTestQueryClient } from "@/test/test-utils";
import { useAuthStore } from "@/stores/auth-store";
import { useChangelogStore } from "@/stores/changelog-store";
import { RegisterPage } from "./RegisterPage";

beforeEach(() => {
  clearTokens();
  localStorage.clear();
  useChangelogStore.setState({ lastSeenVersion: null });
  useAuthStore.setState({
    user: null,
    permissions: [],
    isAuthenticated: false,
    isLoading: false,
    isInitialized: true,
  });
});

afterEach(() => {
  vi.unstubAllGlobals();
  clearTokens();
});

describe("RegisterPage, the first admin's sign-up", () => {
  // What's new opens on a version the browser has not marked seen; the admin
  // who has just installed it is not shown its notes.
  it("marks the running version seen", async () => {
    const server = installFakeServer();
    server.routes["GET /api/v1/auth/setup-status"] = () =>
      json({ needs_setup: true });
    server.routes["GET /api/v1/version"] = () => json({ version: "v1.23.0" });
    server.routes["POST /api/v1/auth/register"] = () =>
      json(authResponse(ADMIN), 201);
    const router = createMemoryRouter(
      [
        { path: "/register", element: <RegisterPage /> },
        { path: "*", element: <p>the app</p> },
      ],
      { initialEntries: ["/register"] },
    );
    const user = userEvent.setup({ delay: null });
    const client = createTestQueryClient();
    render(
      <QueryClientProvider client={client}>
        <RouterProvider router={router} />
      </QueryClientProvider>,
    );

    await screen.findByRole("button", { name: "Create admin account" });
    await user.type(screen.getByLabelText("Display name"), "Admin");
    await user.type(screen.getByLabelText("Email"), "admin@example.com");
    await user.type(screen.getByLabelText("Password"), "Passw0rd!");
    await user.type(screen.getByLabelText("Confirm password"), "Passw0rd!");
    await vi.waitFor(() => {
      expect(client.getQueryData(["version"])).toEqual({ version: "v1.23.0" });
    });
    await user.click(
      screen.getByRole("button", { name: "Create admin account" }),
    );

    expect(await screen.findByText("the app")).toBeInTheDocument();
    expect(useChangelogStore.getState().lastSeenVersion).toBe("1.23.0");
  });
});
