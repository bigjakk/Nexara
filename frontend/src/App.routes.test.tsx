import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";
import { createMemoryRouter, type RouteObject } from "react-router-dom";

import { AppRoot } from "@/components/AppRoot";
import "@/components/layout/AppShell"; // which App loads on demand, too slowly for a test
import { useAuthStore } from "@/stores/auth-store";
import { installFakeServer } from "@/test/fake-server";
import { stubLiveSocket } from "@/test/live-socket";
import { grantPermissions } from "@/test/permissions";
import { renderOnAppClient } from "@/test/save-outcome-kit";
import { routes } from "./App";

let restoreSocket: () => void;

beforeEach(() => {
  installFakeServer();
  restoreSocket = stubLiveSocket();
  grantPermissions("view:cluster");
  useAuthStore.setState({ isAuthenticated: true, isInitialized: true });
});

afterEach(() => {
  vi.unstubAllGlobals();
  restoreSocket();
  useAuthStore.setState(useAuthStore.getInitialState(), true);
});

function Thrower(): never {
  throw new Error("drawn wrong");
}

/** The signed-in branch (ProtectedRoute), its pages swapped for one that throws. */
function throwingBranch(): RouteObject[] {
  const signedIn = routes.find((r) => r.path === undefined);
  return [
    {
      element: signedIn?.element,
      errorElement: signedIn?.errorElement,
      children: [{ path: "*", element: <Thrower /> }],
    },
  ];
}

// Neither an address no route takes nor an error past every boundary shows
// React Router's developer page: the first is a page in the main of the frame
// it was asked under (the shell's, or the portal's), with a way home.
it.each([
  ["/no-such-page", "Page not found", "Go to the dashboard", true, routes],
  ["/portal/no-such-page", "Page not found", "Go to My machines", true, routes],
  [
    "/clusters",
    "This page could not be shown",
    "Go to the dashboard",
    false,
    throwingBranch(),
  ],
])("at %s shows %s", async (path, heading, home, framed, tree) => {
  const router = createMemoryRouter(tree, { initialEntries: [path] });
  renderOnAppClient(<AppRoot router={router} />);

  const title = await screen.findByRole("heading", { name: heading });
  expect(screen.getByRole("link", { name: home })).toBeInTheDocument();
  expect(screen.queryByRole("main")?.contains(title) ?? false).toBe(framed);
  expect(screen.queryByText(/Hey developer/)).toBeNull();
});
