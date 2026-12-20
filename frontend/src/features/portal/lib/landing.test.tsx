import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, render, screen } from "@testing-library/react";
import {
  createMemoryRouter,
  RouterProvider,
  useLocation,
} from "react-router-dom";
import { clearTokens } from "@/lib/api-client";
import {
  ADMIN,
  authResponse,
  installFakeServer,
  json,
  VIEWER,
  type FakeServer,
} from "@/test/fake-server";
import { useAuthStore } from "@/stores/auth-store";
import type { PortalMe, User } from "@/types/api";
import { ProtectedRoute } from "@/components/auth/ProtectedRoute";
import { LoginPage } from "@/features/auth/pages/LoginPage";
import { OIDCCallbackPage } from "@/features/auth/pages/OIDCCallbackPage";
import { holdsNoPermission } from "./landing";
import { LANDING_WAIT_MS } from "./use-portal-landing";

let server: FakeServer;

function portalIs(me: PortalMe | "error") {
  server.routes["GET /api/v1/portal/me"] = () =>
    me === "error" ? json({ error: "x" }, 503) : json(me);
}

function signIn(user: User, permissions: string[]) {
  act(() => {
    useAuthStore.setState({
      user,
      permissions,
      isAuthenticated: true,
      isInitialized: true,
    });
  });
}

function Where() {
  const { pathname, search } = useLocation();
  return <p>{`at ${pathname}${search}`}</p>;
}

function renderApp(start: string) {
  const router = createMemoryRouter(
    [
      { path: "/login", element: <LoginPage /> },
      { path: "/oidc-callback", element: <OIDCCallbackPage /> },
      {
        element: <ProtectedRoute />,
        children: [
          { index: true, element: <p>app root</p> },
          { path: "home", element: <p>admin home</p> },
          { path: "clusters/c1", element: <p>admin cluster</p> },
          { path: "portal", element: <p>portal home</p> },
          { path: "portal/machines/m1", element: <p>portal machine</p> },
          { path: "portal/account/security", element: <Where /> },
          { path: "settings/security", element: <p>admin security</p> },
        ],
      },
    ],
    { initialEntries: [start] },
  );
  render(<RouterProvider router={router} />);
}

beforeEach(() => {
  clearTokens();
  useAuthStore.setState({
    user: null,
    permissions: [],
    isAuthenticated: false,
    isInitialized: true,
    signedOutByUser: false,
  });
  server = installFakeServer();
  server.routes["GET /api/v1/auth/setup-status"] = () =>
    json({ needs_setup: false });
  server.routes["GET /api/v1/auth/sso-status"] = () =>
    json({ oidc_enabled: false });
});
afterEach(() => {
  useAuthStore.setState({
    user: null,
    permissions: [],
    isAuthenticated: false,
  });
});

describe("landing rules", () => {
  it.each([
    [VIEWER, [], true],
    [VIEWER, ["view:vm"], false],
    // The legacy admin is staff whatever its permission list says.
    [ADMIN, [], false],
    [null, [], false],
  ])("holdsNoPermission(%j, %j) is %s", (user, perms, want) => {
    expect(holdsNoPermission(user, perms)).toBe(want);
  });
});

describe("landing wiring", () => {
  it.each([
    [
      "an account with no permission, deep link included",
      VIEWER,
      [],
      "/clusters/c1",
      "portal home",
    ],
    ["staff", VIEWER, ["view:vm"], "/clusters/c1", "admin cluster"],
    ["the legacy admin", ADMIN, [], "/home", "admin home"],
    [
      "no permission, on a portal page",
      VIEWER,
      [],
      "/portal/machines/m1",
      "portal machine",
    ],
  ])("ProtectedRoute: %s", async (_name, user, perms, start, shows) => {
    portalIs({ enabled: true, staff: false, machine_count: 1 });
    signIn(user, perms);
    renderApp(start);
    expect(await screen.findByText(shows)).toBeInTheDocument();
  });

  // The SSO check comes back to /settings/security?sso_step_up=...: keep it.
  it("sends the account pages to their portal copies with the query", async () => {
    portalIs({ enabled: true, staff: false, machine_count: 1 });
    signIn(VIEWER, []);
    renderApp("/settings/security?sso_step_up=abc");
    expect(
      await screen.findByText("at /portal/account/security?sso_step_up=abc"),
    ).toBeInTheDocument();
  });

  it.each([
    [
      "the portal is off",
      { enabled: false, staff: false, machine_count: 0 } as const,
    ],
    ["the portal check fails", "error" as const],
  ])("ProtectedRoute leaves the admin side when %s", async (_n, me) => {
    portalIs(me);
    signIn(VIEWER, []);
    renderApp("/home");
    expect(await screen.findByText("admin home")).toBeInTheDocument();
  });

  it("lets the page through when the portal check never answers", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    server.routes["GET /api/v1/portal/me"] = () =>
      new Promise<Response>(() => undefined);
    signIn(VIEWER, []);
    renderApp("/home");
    expect(screen.queryByText("admin home")).toBeNull();
    await act(async () => {
      await vi.advanceTimersByTimeAsync(LANDING_WAIT_MS + 100);
    });
    expect(await screen.findByText("admin home")).toBeInTheDocument();
    vi.useRealTimers();
  });

  // The sign-in pages go straight on: a check that never answers holds the
  // account once, in ProtectedRoute, not first on the page that signed it in.
  it.each([
    ["the sign-in page", "/login?returnTo=%2Fhome", "admin home"],
    [
      "the single sign-on callback",
      "/oidc-callback?oidc_token=abc",
      "app root",
    ],
  ])(
    "%s waits for a portal check that never answers once",
    async (_n, start, shows) => {
      vi.useFakeTimers({ shouldAdvanceTime: true });
      server.routes["GET /api/v1/portal/me"] = () =>
        new Promise<Response>(() => undefined);
      server.routes["POST /api/v1/auth/oidc/token-exchange"] = () =>
        json(authResponse(VIEWER));
      if (start.startsWith("/login")) signIn(VIEWER, []);
      renderApp(start);
      await vi.waitFor(() => {
        expect(server.times("GET /api/v1/portal/me")).toBe(1);
      });
      await act(async () => {
        await vi.advanceTimersByTimeAsync(LANDING_WAIT_MS + 100);
      });
      expect(await screen.findByText(shows)).toBeInTheDocument();
      vi.useRealTimers();
    },
  );

  it("LoginPage sends a signed-in account with no permission to the portal", async () => {
    portalIs({ enabled: true, staff: false, machine_count: 0 });
    signIn(VIEWER, []);
    renderApp("/login");
    expect(await screen.findByText("portal home")).toBeInTheDocument();
  });
});

describe("OIDCCallbackPage landing", () => {
  it.each([
    ["an account with no permission", VIEWER, "portal home"],
    ["staff", ADMIN, "app root"],
  ])("sends %s on from the callback", async (_n, user, shows) => {
    portalIs({ enabled: true, staff: false, machine_count: 1 });
    server.routes["POST /api/v1/auth/oidc/token-exchange"] = () =>
      json(authResponse(user));
    const router = createMemoryRouter(
      [
        { path: "/oidc-callback", element: <OIDCCallbackPage /> },
        {
          element: <ProtectedRoute />,
          children: [
            { index: true, element: <p>app root</p> },
            { path: "portal", element: <p>portal home</p> },
          ],
        },
      ],
      { initialEntries: ["/oidc-callback?oidc_token=abc"] },
    );
    render(<RouterProvider router={router} />);
    expect(await screen.findByText(shows)).toBeInTheDocument();
  });
});
