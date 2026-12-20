import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Route, Routes } from "react-router-dom";
import { renderWithProviders } from "@/test/test-utils";
import { stubApi } from "@/test/fetch-stub";
import { VIEWER } from "@/test/fake-server";
import { useAuthStore } from "@/stores/auth-store";
import { useBrandingStore } from "@/stores/branding-store";
import { usePortalSocketStore } from "@/stores/portal-socket-store";
import { useWebSocketStore } from "@/stores/websocket-store";
import { PortalLayout } from "./PortalLayout";

const connect = vi.fn();
const portalConnect = vi.fn();
const portalDisconnect = vi.fn();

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
  usePortalSocketStore.setState({
    connect: portalConnect,
    disconnect: portalDisconnect,
  });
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
  it("frames the page with the provider's name, an account menu and its own socket, not the event hub's", async () => {
    const user = userEvent.setup({ delay: null });
    signIn([]);
    const { unmount } = renderLayout();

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
    expect(portalConnect).toHaveBeenCalledTimes(1);
    unmount();
    expect(portalDisconnect).toHaveBeenCalledTimes(1);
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
