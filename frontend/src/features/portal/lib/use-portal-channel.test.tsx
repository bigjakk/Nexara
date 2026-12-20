import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, renderHook } from "@testing-library/react";
import { usePortalSocketStore } from "@/stores/portal-socket-store";
import { deliverPortalFrame } from "@/test/live-socket";
import { PORTAL_FRAME_STALE_MS, usePortalChannel } from "./use-portal-channel";

const channel = "portal:u1:machine:m1";

function deliver(payload: unknown) {
  act(() => {
    deliverPortalFrame(channel, payload);
  });
}

beforeEach(() => {
  vi.useFakeTimers();
  usePortalSocketStore.setState({
    status: "connected",
    socket: null,
    listeners: new Map(),
    confirmed: new Set([channel]),
    lastFrameAt: new Map(),
  });
});
afterEach(() => {
  vi.useRealTimers();
  usePortalSocketStore.setState({
    status: "disconnected",
    listeners: new Map(),
    confirmed: new Set(),
    lastFrameAt: new Map(),
  });
});

// Live means: connected, the channel confirmed, and a frame within the window.
describe("usePortalChannel", () => {
  it.each([
    {
      name: "connected, confirmed, a frame",
      connected: true,
      confirmed: true,
      frame: true,
      live: true,
    },
    {
      name: "no frame yet",
      connected: true,
      confirmed: true,
      frame: false,
      live: false,
    },
    {
      name: "the channel refused",
      connected: true,
      confirmed: false,
      frame: true,
      live: false,
    },
    {
      name: "the socket down",
      connected: false,
      confirmed: true,
      frame: true,
      live: false,
    },
  ])("$name: live is $live", ({ connected, confirmed, frame, live }) => {
    usePortalSocketStore.setState({
      status: connected ? "connected" : "reconnecting",
      confirmed: new Set(confirmed ? [channel] : []),
    });
    const onFrame = vi.fn();
    const { result } = renderHook(() => usePortalChannel(channel, onFrame));
    if (frame) deliver({ state: "running" });
    expect(result.current).toBe(live);
    if (frame) expect(onFrame).toHaveBeenCalledWith({ state: "running" });
  });

  it("goes quiet after the window without a frame, and live again with the next", () => {
    const { result } = renderHook(() => usePortalChannel(channel, vi.fn()));
    deliver({});
    expect(result.current).toBe(true);
    act(() => {
      vi.advanceTimersByTime(PORTAL_FRAME_STALE_MS);
    });
    expect(result.current).toBe(false);
    deliver({});
    expect(result.current).toBe(true);
  });

  it("is live at once for a second caller on a channel already live", () => {
    renderHook(() => usePortalChannel(channel, vi.fn()));
    deliver({});
    const { result } = renderHook(() => usePortalChannel(channel, vi.fn()));
    expect(result.current).toBe(true);
  });

  it("leaves the channel when unmounted", () => {
    const { unmount } = renderHook(() => usePortalChannel(channel, vi.fn()));
    expect(usePortalSocketStore.getState().listeners.has(channel)).toBe(true);
    unmount();
    expect(usePortalSocketStore.getState().listeners.has(channel)).toBe(false);
  });
});
