import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup } from "@testing-library/react";
import { renderWithProviders } from "@/test/test-utils";
import { ADMIN, VIEWER } from "@/test/fake-server";
import { useAuthStore } from "@/stores/auth-store";
import { useWebSocketStore } from "@/stores/websocket-store";
import type { User } from "@/types/api";
import { useLiveUpdates } from "./useLiveUpdates";

const connect = vi.fn();
const disconnect = vi.fn();
const none: string[] = [];

function Probe() {
  useLiveUpdates(none);
  return null;
}

afterEach(() => {
  // Unmount first: resetting the store under a mounted probe would connect it.
  cleanup();
  vi.clearAllMocks();
  useAuthStore.setState({ user: null, permissions: [] });
});

describe("useLiveUpdates", () => {
  // An account holding no permission (a portal user) must not take a hub slot.
  it.each<[string, User, string[], boolean]>([
    ["no permission", VIEWER, [], false],
    ["a permission", VIEWER, ["view:vm"], true],
    ["the legacy admin", ADMIN, [], true],
  ])("with %s the event socket opens: %s", (_n, user, permissions, opens) => {
    useAuthStore.setState({ user, permissions });
    useWebSocketStore.setState({ connect, disconnect });
    renderWithProviders(<Probe />);
    expect(connect).toHaveBeenCalledTimes(opens ? 1 : 0);
  });
});
