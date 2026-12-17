import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Route, Routes } from "react-router-dom";
import { renderWithProviders } from "@/test/test-utils";
import { stubApi } from "@/test/fetch-stub";
import { VIEWER } from "@/test/fake-server";
import { FakeRfb } from "@/test/mocks";
import {
  installMockWebSocket,
  MockWebSocket,
} from "@/features/console/console.mocks";
import { useAuthStore } from "@/stores/auth-store";
import type { PortalMachineDetail } from "@/types/api";
import { ALL_PERMISSIONS, detail, snapshots } from "../portal.fixtures";
import { PortalLayout } from "../components/PortalLayout";
import { PortalMachinePage } from "./PortalMachinePage";

// The real console in the real frame and routes: every dial mints an audited
// token, so the mints are what a person's Activity would show.
vi.mock("@novnc/novnc", async () => (await import("@/test/mocks")).rfbMock());
vi.mock("@/hooks/useIsMobile", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/hooks/useIsMobile")>()),
  useIsMobile: () => false,
}));

const M = "/api/v1/portal/machines/m1";
const MINT = `POST ${M}/console-token`;

function stub(
  machine: PortalMachineDetail,
  writes: Record<string, unknown> = {},
) {
  return stubApi(
    {
      "/api/v1/settings/branding": { app_title: "Example Cloud" },
      [M]: machine,
      [`${M}/addresses`]: { available: false, reason: "unavailable" },
      [`${M}/snapshots`]: snapshots(),
    },
    {
      [MINT]: {
        token: "t",
        expires_in: 60,
        ws_path: `/ws/vnc?portal_machine_id=m1`,
      },
      ...writes,
    },
  );
}

function renderAt(path: string) {
  act(() => {
    useAuthStore.setState({
      user: VIEWER,
      permissions: [],
      isAuthenticated: true,
    });
  });
  return renderWithProviders(
    <Routes>
      <Route path="/portal" element={<PortalLayout />}>
        <Route path="machines/:machineId" element={<PortalMachinePage />} />
        <Route
          path="machines/:machineId/snapshots"
          element={<PortalMachinePage tab="snapshots" />}
        />
      </Route>
    </Routes>,
    { router: { initialEntries: [path] } },
  );
}

beforeEach(() => {
  installMockWebSocket();
  FakeRfb.made.length = 0;
});
afterEach(() => {
  vi.unstubAllGlobals();
  useAuthStore.setState({
    user: null,
    permissions: [],
    isAuthenticated: false,
  });
});

describe("PortalMachinePage console", () => {
  it("waits on a link to another tab, then keeps one console across tabs and the move to a tab of its own", async () => {
    const user = userEvent.setup({ delay: null });
    const api = stub(detail({ permissions: ALL_PERMISSIONS }));
    const mints = () => api.sent.filter((r) => r === MINT).length;
    renderAt("/portal/machines/m1/snapshots");
    expect(await screen.findByText("portal-20261216-0412")).toBeInTheDocument();
    expect(mints()).toBe(0);

    await user.click(screen.getByRole("tab", { name: "Overview" }));
    await waitFor(() => {
      expect(MockWebSocket.instances).toHaveLength(1);
    });
    act(() => {
      MockWebSocket.instances[0]?.deliverConnected();
      FakeRfb.made[0]?.fire("connect");
    });
    expect(screen.getByText("Click the screen to type.")).toBeInTheDocument();

    // A remount would dial again and show "Connecting…" at once.
    await user.click(screen.getByRole("tab", { name: "Snapshots" }));
    expect(await screen.findByText("portal-20261216-0412")).toBeInTheDocument();
    // Still connected, out of sight with the overview.
    expect(
      screen
        .getByText("Click the screen to type.")
        .closest('[role="tabpanel"]'),
    ).toHaveAttribute("hidden");
    await user.click(screen.getByRole("tab", { name: "Overview" }));
    expect(screen.getByText("Click the screen to type.")).toBeInTheDocument();
    expect(screen.queryByText("Connecting…")).toBeNull();

    const link = screen.getByRole("link", { name: "Open in new tab" });
    link.addEventListener("click", (e) => {
      e.preventDefault();
    });
    await user.click(link);
    await user.click(screen.getByRole("tab", { name: "Snapshots" }));
    await user.click(await screen.findByRole("tab", { name: "Overview" }));
    expect(
      screen.getByText("The console is open in another tab."),
    ).toBeInTheDocument();
    expect(mints()).toBe(1);
    expect(MockWebSocket.instances).toHaveLength(1);
  });

  it("dials once when the person starts the machine", async () => {
    const user = userEvent.setup({ delay: null });
    stub(detail({ state: "stopped", permissions: ALL_PERMISSIONS }), {
      [`POST ${M}/power/start`]: { status: "requested" },
    });
    const { queryClient } = renderAt("/portal/machines/m1");
    await user.click(await screen.findByRole("button", { name: "Start" }));
    expect(await screen.findByText("Requested…")).toBeInTheDocument();

    // The machine runs: its state and the settled request arrive in two renders.
    const api = stub(detail({ permissions: ALL_PERMISSIONS }));
    await queryClient.refetchQueries({ queryKey: ["portal", "machine", "m1"] });
    await waitFor(() => {
      expect(MockWebSocket.instances).toHaveLength(1);
    });
    expect(screen.queryByText("Requested…")).toBeNull();
    expect(api.sent.filter((r) => r === MINT)).toHaveLength(1);
  });
});
