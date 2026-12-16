import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Route, Routes } from "react-router-dom";
import { renderWithProviders } from "@/test/test-utils";
import { stubApi } from "@/test/fetch-stub";
import { VIEWER } from "@/test/fake-server";
import { useAuthStore } from "@/stores/auth-store";
import { useBrandingStore } from "@/stores/branding-store";
import { useWebSocketStore } from "@/stores/websocket-store";
import { PortalLayout } from "./PortalLayout";

const connect = vi.fn();

function renderLayout() {
  return renderWithProviders(
    <Routes>
      <Route path="/portal" element={<PortalLayout />}>
        <Route index element={<p>machines here</p>} />
      </Route>
    </Routes>,
    { router: { initialEntries: ["/portal"] } },
  );
}

function signIn(permissions: string[]) {
  act(() => {
    useAuthStore.setState({ user: VIEWER, permissions, isAuthenticated: true });
  });
}

beforeEach(() => {
  stubApi({ "/api/v1/settings/branding": { app_title: "Example Cloud" } });
  useWebSocketStore.setState({ connect });
  useBrandingStore.setState({ appTitle: "Example Cloud" });
});
afterEach(() => {
  vi.unstubAllGlobals();
  vi.clearAllMocks();
  useAuthStore.setState({
    user: null,
    permissions: [],
    isAuthenticated: false,
  });
});

describe("PortalLayout", () => {
  it("frames the page with the provider's name, an account menu and no event socket", async () => {
    const user = userEvent.setup({ delay: null });
    signIn([]);
    renderLayout();

    expect(screen.getByText("Example Cloud")).toBeInTheDocument();
    expect(screen.getByText("machines here")).toBeInTheDocument();
    expect(document.getElementById("main-content")).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: /Viewer/ }));
    expect(
      await screen.findByRole("menuitem", { name: "Profile" }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("menuitem", { name: "Security" }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("menuitem", { name: "Sign out" }),
    ).toBeInTheDocument();
    expect(screen.queryByRole("menuitem", { name: "Admin" })).toBeNull();
    expect(connect).not.toHaveBeenCalled();
  });

  it("offers staff the way back to the admin side", async () => {
    const user = userEvent.setup({ delay: null });
    signIn(["view:vm"]);
    renderLayout();
    await user.click(screen.getByRole("button", { name: /Viewer/ }));
    expect(
      await screen.findByRole("menuitem", { name: "Admin" }),
    ).toBeInTheDocument();
  });
});
