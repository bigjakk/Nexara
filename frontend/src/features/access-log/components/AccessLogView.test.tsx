import { afterEach, expect, it, vi } from "vitest";
import { act, screen, waitFor } from "@testing-library/react";
import { renderWithProviders } from "@/test/test-utils";
import { stubApi } from "@/test/fetch-stub";
import { setupUser } from "@/test/user";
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

const COUNTS = {
  "client-errors": 0,
  requests: 3,
  "server-errors": 0,
  unauthenticated: 0,
};
const TABLE = {
  others: { ...COUNTS, requests: 0 },
  rows: [{ ...COUNTS, key: "192.0.2.9", last: 1764100000 }],
  tracked: 1,
  truncated: false,
};

// A row of the statistics sets that value as the log's filter and closes the
// window: the log is read again with the client.
it("a Client row of the statistics filters the log by that client", async () => {
  const empty = { complete: true, entries: [], gaps: [], "invalid-lines": 0 };
  const api = stubApi({
    [`${LOG}?limit=500`]: empty,
    [`${LOG}?client=192.0.2.9&limit=500`]: empty,
    [`${LOG}/stats?top=25`]: {
      "auth-ids": TABLE,
      clients: TABLE,
      "path-groups": TABLE,
      statuses: TABLE,
      complete: true,
      gaps: [],
      histogram: { bucket: 60, counts: [COUNTS], start: 1764100000 },
      "invalid-lines": 0,
      since: 1764100000,
      until: 1764103600,
      total: COUNTS,
    },
  });
  const user = setupUser();
  renderWithProviders(<AccessLogView host={HOST} />);
  await user.click(await screen.findByRole("button", { name: "Statistics" }));
  // The first table is the Client one.
  const [clientRow] = await screen.findAllByRole("cell", { name: "192.0.2.9" });
  await user.click(clientRow as HTMLElement);
  await waitFor(() => {
    expect(api.sent).toContain(`GET ${LOG}?client=192.0.2.9&limit=500`);
  });
});

// Each opening of Statistics reads afresh: the window's read is not kept.
it("reads the statistics again on every opening", async () => {
  const api = stubApi({
    [`${LOG}?limit=500`]: {
      complete: true,
      entries: [],
      gaps: [],
      "invalid-lines": 0,
    },
    [`${LOG}/stats?top=25`]: {
      "auth-ids": TABLE,
      clients: TABLE,
      "path-groups": TABLE,
      statuses: TABLE,
      complete: true,
      gaps: [],
      histogram: { bucket: 60, counts: [COUNTS], start: 1764100000 },
      "invalid-lines": 0,
      since: 1764100000,
      until: 1764103600,
      total: COUNTS,
    },
  });
  const user = setupUser();
  renderWithProviders(<AccessLogView host={HOST} />);
  const reads = () => api.sent.filter((r) => r.includes("/stats")).length;
  for (const expected of [1, 2]) {
    await user.click(await screen.findByRole("button", { name: "Statistics" }));
    await screen.findAllByRole("cell", { name: "192.0.2.9" });
    expect(reads()).toBe(expected);
    await user.keyboard("{Escape}");
    await waitFor(() => {
      expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    });
  }
});
