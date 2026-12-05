import { afterEach, expect, it, vi } from "vitest";
import { act, screen } from "@testing-library/react";
import { renderWithProviders } from "@/test/test-utils";
import { stubApi } from "@/test/fetch-stub";
import type { HostRef } from "@/lib/host-ref";
import { AccessLogView } from "./AccessLogView";

const HOST: HostRef = { kind: "pve-node", clusterId: "c1", node: "pve-01" };
const LOG = "/api/v1/clusters/c1/nodes/pve-01/access-log";

const entry = (uri: string, time: number) => ({
  "auth-id": "alice@pve",
  client: "192.0.2.5",
  method: "GET",
  uri,
  status: 200,
  time,
  "utc-offset": 0,
});

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

// Live mode follows the log from the first page's head-cursor and puts what it
// reads above the rows it has; a node's reads are the 500-request pages.
it("live mode reads after the head-cursor and shows the new requests first", async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
  const api = stubApi({
    [`${LOG}?limit=500`]: {
      complete: true,
      entries: [entry("/api2/json/nodes", 1764100000)],
      gaps: [],
      "head-cursor": "h-1",
      "invalid-lines": 0,
    },
    [`${LOG}?limit=500&after=h-1`]: {
      complete: true,
      entries: [entry("/api2/json/version", 1764100005)],
      gaps: [],
      "head-cursor": "h-2",
      "invalid-lines": 0,
    },
  });
  renderWithProviders(<AccessLogView host={HOST} />);
  await screen.findByText("/api2/json/nodes");
  await act(() => vi.advanceTimersByTimeAsync(3100));
  const rows = await screen.findAllByRole("row");
  expect(api.sent).toContain(`GET ${LOG}?limit=500&after=h-1`);
  expect(rows[1]).toHaveTextContent("/api2/json/version");
});
