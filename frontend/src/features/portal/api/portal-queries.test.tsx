import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, renderHook, waitFor } from "@testing-library/react";
import { apiClient } from "@/lib/api-client";
import { useAuthStore } from "@/stores/auth-store";
import { usePortalSocketStore } from "@/stores/portal-socket-store";
import { VIEWER } from "@/test/fake-server";
import { deliverPortalFrame } from "@/test/live-socket";
import { createTestQueryClient, createWrapper } from "@/test/test-utils";
import { detail, machine } from "../portal.fixtures";
import {
  portalKeys,
  usePortalMachine,
  usePortalMachines,
} from "./portal-queries";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

beforeEach(() => {
  useAuthStore.setState({ user: VIEWER, isAuthenticated: true });
});
afterEach(() => {
  useAuthStore.setState({ user: null, isAuthenticated: false });
  usePortalSocketStore.setState({
    status: "disconnected",
    listeners: new Map(),
    confirmed: new Set(),
    lastFrameAt: new Map(),
  });
});

interface Row {
  name: string;
  use: () => { data: unknown };
  /** Answers the query's first read. */
  respond: () => void;
  key: readonly unknown[];
  channel: string;
  first: unknown;
  pushed: unknown;
  poll: number;
}

const rows: Row[] = [
  {
    name: "usePortalMachine",
    use: () => usePortalMachine("m1", false),
    respond: () => {
      vi.mocked(apiClient.get).mockResolvedValue(detail());
    },
    key: portalKeys.machine("m1"),
    channel: `portal:${VIEWER.id}:machine:m1`,
    first: detail(),
    pushed: detail({ state: "stopped" }),
    poll: 5_000,
  },
  {
    name: "usePortalMachines",
    use: () => usePortalMachines(),
    respond: () => {
      vi.mocked(apiClient.list).mockResolvedValue([machine()]);
    },
    key: portalKeys.machines,
    channel: `portal:${VIEWER.id}:machines`,
    first: [machine()],
    pushed: [machine({ state: "stopped" })],
    poll: 15_000,
  },
];

// Each query takes its answer from its channel, and polls only while that channel
// is not live.
describe.each(rows)(
  "$name",
  ({ use, respond, key, channel, first, pushed, poll }) => {
    it("takes the pushed answer and stops polling while the channel is live", async () => {
      respond();
      const client = createTestQueryClient({ keepCache: true });
      const { result } = renderHook(use, {
        wrapper: createWrapper({ client, router: false }),
      });
      await waitFor(() => {
        expect(result.current.data).toEqual(first);
      });
      const interval = () =>
        client.getQueryCache().find({ queryKey: key })?.observers[0]?.options
          .refetchInterval;
      expect(interval()).toBe(poll);

      act(() => {
        usePortalSocketStore.setState({
          status: "connected",
          confirmed: new Set([channel]),
        });
        deliverPortalFrame(channel, pushed);
      });
      expect(result.current.data).toEqual(pushed);
      expect(interval()).toBe(false);
    });
  },
);
