import { afterEach, expect, it, vi } from "vitest";
import { act, screen, waitFor } from "@testing-library/react";
import { renderWithProviders } from "@/test/test-utils";
import { listOf, stubApi } from "@/test/fetch-stub";
import { setupUser } from "@/test/user";
import type { HostRef } from "@/lib/host-ref";
import { JournalView } from "./JournalView";

const HOST: HostRef = { kind: "pve-node", clusterId: "c1", node: "pve-01" };

const JOURNAL = "/api/v1/clusters/c1/nodes/pve-01/journal";
const FIRST = `${JOURNAL}?structured=1&lastentries=500`;
const LINE = {
  time_us: 1764100000000000,
  identifier: "pveproxy",
  message: "worker started",
};
const PAGE = {
  first_cursor: "s=01;i=1",
  last_cursor: "s=01;i=1",
  entries: [LINE],
};

// The default span: from the local midnight 3 days back to tomorrow's, read as
// its newest lines before its end.
const midnight = (days: number) => {
  const d = new Date();
  d.setHours(0, 0, 0, 0);
  d.setDate(d.getDate() + days);
  return String(Math.floor(d.getTime() / 1000));
};
const SPAN = `${JOURNAL}?structured=1&until=${midnight(1)}&lastentries=5000`;

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

const reads = (sent: string[]) =>
  sent.filter((r) => r === `GET ${FIRST}`).length;

// Listing a node's units passes Proxmox's 30 s limit once its journal holds
// enough SSH logins, so the log is read without the filters' choices, and the
// units offered are the node's services.
it("reads the log apart from the filters' choices, and never the journal's units", async () => {
  const api = stubApi({
    [FIRST]: PAGE,
    [`${JOURNAL}?structured=1&lastentries=1&identifiers=1`]: {
      ...PAGE,
      identifiers: ["pvedaemon", "pveproxy"],
    },
    "/api/v1/clusters/c1/nodes/pve-01/services": listOf([
      { service: "pveproxy", "unit-state": "enabled" },
      { service: "postfix", "unit-state": "enabled" },
      { service: "chrony", "unit-state": "not-found" },
    ]),
  });
  const { container } = renderWithProviders(<JournalView host={HOST} />);
  await screen.findByText(/pveproxy: worker started$/);
  const offered = () =>
    [...container.querySelectorAll("datalist")].map((list) =>
      [...list.options].map((o) => o.value),
    );
  await waitFor(() => {
    expect(offered()).toEqual([
      ["pveproxy", "postfix.service"],
      ["pvedaemon", "pveproxy"],
    ]);
  });
  expect(api.sent.filter((r) => r.includes("units="))).toEqual([]);
});

// The view builds on its reads, so an inventory event, which invalidates the
// cluster's queries, must not read the journal again and throw away the lines
// it paged and followed.
it("keeps its read when the cluster's queries are invalidated", async () => {
  const api = stubApi({ [FIRST]: PAGE });
  const { queryClient } = renderWithProviders(<JournalView host={HOST} />);
  await screen.findByText(/pveproxy: worker started$/);
  await act(() =>
    queryClient.invalidateQueries({ queryKey: ["clusters", "c1", "nodes"] }),
  );
  expect(reads(api.sent)).toBe(1);
});

// Update reads the span again even when its days are unchanged, as Proxmox's
// view does.
it("reads an unchanged time span again on Update", async () => {
  const api = stubApi({ [FIRST]: PAGE, [SPAN]: PAGE });
  const user = setupUser();
  renderWithProviders(<JournalView host={HOST} />);
  await user.click(screen.getByRole("button", { name: "Time span" }));
  const spanReads = () => api.sent.filter((r) => r === `GET ${SPAN}`).length;
  await waitFor(() => {
    expect(spanReads()).toBe(1);
  });
  await user.click(screen.getByRole("button", { name: "Update" }));
  await waitFor(() => {
    expect(spanReads()).toBe(2);
  });
});

// A first read with nothing in it and no cursor is not the end of following:
// the next tick reads the newest page again, as Proxmox's view does.
it("reads the newest page again until a read carries a cursor", async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
  const answers = [{ first_cursor: "", last_cursor: "", entries: [] }, PAGE];
  stubApi({
    [FIRST]: () =>
      new Response(JSON.stringify(answers.shift()), {
        headers: { "Content-Type": "application/json" },
      }),
  });
  renderWithProviders(<JournalView host={HOST} />);
  await screen.findByText("Nothing logged.");
  await act(() => vi.advanceTimersByTimeAsync(2000));
  expect(
    await screen.findByText(/pveproxy: worker started$/),
  ).toBeInTheDocument();
});

// A full read inside the span says the span holds more: a busy node's few
// days pass what one answer may carry.
it("says when a time span holds more than its newest lines", async () => {
  const since = Number(midnight(-3));
  const entries = Array.from({ length: 5000 }, (_, i) => ({
    time_us: (since + i) * 1_000_000,
    identifier: "pveproxy",
    message: `line ${String(i)}`,
  }));
  stubApi({
    [FIRST]: PAGE,
    [SPAN]: { first_cursor: "s=01;i=1", last_cursor: "s=01;i=2", entries },
  });
  const user = setupUser();
  renderWithProviders(<JournalView host={HOST} />);
  await user.click(screen.getByRole("button", { name: "Time span" }));
  expect(await screen.findByText(/pveproxy: line 0$/)).toBeInTheDocument();
  expect(
    screen.getByText(/Showing the newest 5000 lines of this span/),
  ).toBeInTheDocument();
});
