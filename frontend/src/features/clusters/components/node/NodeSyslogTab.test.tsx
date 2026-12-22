import { afterEach, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { renderWithProviders } from "@/test/test-utils";
import { stubApi } from "@/test/fetch-stub";
import type { HostRef } from "@/lib/host-ref";
import { SyslogTab } from "./NodeSyslogTab";

const HOST: HostRef = { kind: "pve-node", clusterId: "c1", node: "pve-01" };

const NODE = "/api/v1/clusters/c1/nodes/pve-01";
const RECORDS = {
  first_cursor: "s=01;i=1",
  last_cursor: "s=01;i=2",
  host: "pve-01",
  entries: [
    {
      time_us: 1764100000000000,
      identifier: "pveproxy",
      pid: 1234,
      message: "worker started",
      priority: 3,
    },
    { reboot: true, time_us: 1764100001000000 },
  ],
};

afterEach(() => {
  vi.unstubAllGlobals();
});

// A node from pve-manager 9.2.4 shows Proxmox's journal view, structured and
// coloured by priority; an older one keeps the syslog reader, as its node
// refuses the journal's filters.
it.each([
  { version: "pve-manager/9.3.1/0123abcd", reads: "journal" },
  { version: "pve-manager/9.2.3/0123abcd", reads: "syslog" },
])("a node on $version reads its $reads", async ({ version, reads }) => {
  const api = stubApi({
    [`${NODE}/journal?structured=1&lastentries=500`]: RECORDS,
    [`${NODE}/syslog?limit=500&since=24h`]: { items: [], total: 0 },
  });
  renderWithProviders(<SyslogTab host={HOST} version={version} />);
  await waitFor(() => {
    expect(
      ["journal", "syslog"].filter((log) =>
        api.sent.some((r) => r.startsWith(`GET ${NODE}/${log}?`)),
      ),
    ).toEqual([reads]);
  });
  if (reads === "journal") {
    const line = await screen.findByText(
      /pve-01 pveproxy\[1234\]: worker started$/,
    );
    expect(line).toHaveClass("text-destructive");
    expect(screen.getByText(/-- Reboot --$/)).toBeInTheDocument();
  }
});

// The newest page holds the last lines, so its range is the lines' own numbers,
// not a page boundary; a step back asks only for the lines before it.
it("the syslog reader names the lines on the page it shows and steps back from them", async () => {
  const lines = Array.from({ length: 450 }, (_, i) => ({
    n: 351 + i,
    t: `line ${String(351 + i)}`,
  }));
  const api = stubApi({
    [`${NODE}/syslog?limit=500&since=24h`]: { items: lines, total: 1200 },
    [`${NODE}/syslog?start=0&limit=350&since=24h`]: { items: [], total: 1200 },
  });
  renderWithProviders(
    <SyslogTab host={HOST} version="pve-manager/9.2.3/0123abcd" />,
  );
  expect(await screen.findByText("351–800 of 1,200 entries")).toBeVisible();
  await userEvent
    .setup()
    .click(screen.getByRole("button", { name: "Previous page" }));
  await waitFor(() => {
    expect(api.sent).toContain(
      `GET ${NODE}/syslog?start=0&limit=350&since=24h`,
    );
  });
});
