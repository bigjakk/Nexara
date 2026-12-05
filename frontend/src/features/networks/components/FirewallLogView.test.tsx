import { afterEach, expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";
import { renderWithProviders } from "@/test/test-utils";
import { stubApi } from "@/test/fetch-stub";
import { fill, setupUser } from "@/test/user";
import { FirewallLogView } from "./FirewallLogView";

const LOG = "/api/v1/clusters/c1/nodes/pve-01/firewall/log";

afterEach(() => {
  vi.unstubAllGlobals();
});

// A range goes to Proxmox as since and until (epoch seconds), and the pager
// moves by offset over Proxmox's total: the newest page is its last 500 lines.
it("reads a time range as since and until, and pages it by Proxmox's total", async () => {
  const since = Date.parse("2026-11-01T00:00") / 1000;
  const until = Date.parse("2026-11-02T00:00") / 1000;
  const lines = (n: number) =>
    [n, n + 1].map((i) => ({ n: i, t: `line ${String(i)}` }));
  const range = (start: number) =>
    `${LOG}?start=${String(start)}&limit=500&since=${String(since)}&until=${String(until)}`;
  const api = stubApi({
    // dump_logfile's answer for an empty log (pve-common PVE/Tools.pm).
    [`${LOG}?start=0&limit=500`]: {
      items: [{ n: 1, t: "no content" }],
      total: 1,
    },
    [range(0)]: { items: lines(1), total: 1200 },
    [range(700)]: { items: lines(701), total: 1200 },
    [range(200)]: { items: lines(201), total: 1200 },
  });
  const user = setupUser();
  renderWithProviders(
    <FirewallLogView clusterId="c1" node="pve-01" scope="node" />,
  );
  await screen.findByText("no content");

  await user.click(screen.getByRole("button", { name: "Time range" }));
  fill(screen.getByLabelText("Since"), "2026-11-01T00:00");
  fill(screen.getByLabelText("Until"), "2026-11-02T00:00");
  await screen.findByText("Lines 701–702 of 1200");
  await user.click(screen.getByRole("button", { name: "Previous page" }));
  await screen.findByText("Lines 201–202 of 1200");

  expect(api.sent).toEqual(
    expect.arrayContaining([
      `GET ${range(0)}`,
      `GET ${range(700)}`,
      `GET ${range(200)}`,
    ]),
  );
});

// A guest's log is read from the guest's own route, not a node's.
it("reads a guest's log from the guest's route", async () => {
  const api = stubApi({
    "/api/v1/clusters/c1/vms/101/firewall/log?start=0&limit=500": {
      items: [{ n: 1, t: "101 line" }],
      total: 1,
    },
  });
  renderWithProviders(
    <FirewallLogView clusterId="c1" vmid="101" scope="guest" />,
  );

  await screen.findByText("101 line");
  expect(api.sent).toEqual([
    "GET /api/v1/clusters/c1/vms/101/firewall/log?start=0&limit=500",
  ]);
});
