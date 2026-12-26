import { afterEach, expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";
import { createMemoryRouter, Outlet } from "react-router-dom";

import {
  ADMIN,
  authResponse,
  installFakeServer,
  json,
  VIEWER,
} from "@/test/fake-server";
import { hasShownStaffApp, noteStaffAppShown } from "@/lib/staff-app";
import { PATIENCE_MS } from "@/test/save-outcome-kit";
import type { AuthResponse } from "@/types/api";

afterEach(() => {
  vi.unstubAllGlobals();
  localStorage.clear();
});

/** Opens the app anew, as a page load does, and says which staff code it fetched. */
async function load(path: string, session?: AuthResponse) {
  vi.resetModules();
  const fetched: string[] = [];
  vi.doMock("@/components/layout/AppShell", () => {
    fetched.push("shell");
    return { AppShell: () => <Outlet /> };
  });
  vi.doMock("@/features/dashboard/pages/DashboardPage", () => {
    fetched.push("dashboard");
    return { DashboardPage: () => <p>Fleet</p> };
  });
  const server = installFakeServer();
  server.routes["GET /api/v1/portal/me"] = () =>
    json({ enabled: true, staff: false, machine_count: 0 });
  const { useAuthStore } = await import("@/stores/auth-store");
  useAuthStore.setState({ isInitialized: true });
  if (session) {
    (await import("@/lib/api-client")).storeTokens(session);
    useAuthStore.getState().setAuthFromResponse(session);
  }
  const { routes } = await import("./App");
  const { AppRoot } = await import("@/components/AppRoot");
  const { renderOnAppClient } = await import("@/test/save-outcome-kit");
  const router = createMemoryRouter(routes, { initialEntries: [path] });
  renderOnAppClient(<AppRoot router={router} />);
  return fetched;
}

// Two thirds of the code there is belongs to the staff app: someone who signs in
// to their machine, often on a phone, does not wait for it. Staff do not either:
// a browser that has shown it asks for it before it knows who is there.
it.each([
  {
    what: "a customer",
    session: authResponse(VIEWER),
    sees: "My machines",
    staff: false,
  },
  { what: "the sign-in page", path: "/login", sees: "Sign in", staff: false },
  { what: "staff", session: authResponse(ADMIN), sees: "Fleet", staff: true },
  {
    what: "the sign-in page where staff have signed in before",
    path: "/login",
    sees: "Sign in",
    shownBefore: true,
    staff: true,
  },
])(
  "fetches the staff app's code for $what: $staff",
  async ({ path = "/", session, sees, shownBefore, staff }) => {
    if (shownBefore) noteStaffAppShown();
    const fetched = await load(path, session);
    await screen.findAllByText(sees, undefined, { timeout: PATIENCE_MS });
    await vi.waitFor(() => {
      expect(fetched.sort()).toEqual(staff ? ["dashboard", "shell"] : []);
    });
    expect(hasShownStaffApp()).toBe(staff);
  },
);
