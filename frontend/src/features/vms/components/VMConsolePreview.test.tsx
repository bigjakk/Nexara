import { afterEach, expect, it, vi } from "vitest";
import { act, screen, waitFor } from "@testing-library/react";
import { renderWithProviders } from "@/test/test-utils";
import { stubApi } from "@/test/fetch-stub";
import { FakeRfb } from "@/test/mocks";
import {
  installMockWebSocket,
  MockWebSocket,
} from "@/features/console/console.mocks";
import { VMConsolePreview } from "./VMConsolePreview";

vi.mock("@novnc/novnc", async () => (await import("@/test/mocks")).rfbMock());

afterEach(() => {
  Object.defineProperty(document, "visibilityState", {
    value: "visible",
    configurable: true,
  });
});

// A hidden tab pauses the preview: the disconnect that asks for, which noVNC
// reports after the fact, and the socket's close are no failure.
it("reads Paused, not Console unavailable, once the tab is hidden", async () => {
  installMockWebSocket();
  FakeRfb.made = [];
  stubApi({}, { "POST /api/v1/auth/console-token": { token: "token01" } });
  renderWithProviders(
    <VMConsolePreview
      clusterId="c1"
      node="pve-01"
      vmid={101}
      onOpen={vi.fn()}
    />,
  );
  await waitFor(() => {
    expect(MockWebSocket.instances).toHaveLength(1);
  });
  const ws = MockWebSocket.instances[0];
  act(() => {
    ws?.deliverConnected();
    FakeRfb.made[0]?.fire("connect");
  });

  Object.defineProperty(document, "visibilityState", {
    value: "hidden",
    configurable: true,
  });
  act(() => {
    document.dispatchEvent(new Event("visibilitychange"));
  });
  act(() => {
    FakeRfb.made[0]?.fire("disconnect");
    ws?.deliverClose(1000);
  });

  expect(screen.getByText("Paused")).toBeInTheDocument();
  expect(screen.queryByText("Console unavailable")).toBeNull();
});
