import { describe, it, expect, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import { onlineManager } from "@tanstack/react-query";
import userEvent from "@testing-library/user-event";
import { apiClient } from "@/lib/api-client";
import { renderWithProviders } from "@/test/test-utils";
import {
  guestRRDSource,
  nodeRRDSource,
  storageRRDSource,
} from "../api/rrd-queries";
import {
  NODE_RRD_CHARTS,
  rrdHasData,
  rrdRows,
  STORAGE_RRD_CHARTS,
} from "../lib/rrd";
import { ProxmoxHistoryPanel } from "./ProxmoxHistoryPanel";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

describe("rrdRows", () => {
  it("scales fractions, converts to ms and nulls a series Proxmox left out", () => {
    const cpu = NODE_RRD_CHARTS.find((c) => c.id === "cpu");
    if (!cpu) throw new Error("NODE_RRD_CHARTS has no cpu chart");
    const rows = rrdRows([{ time: 100, cpu: 0.25 }, { time: 160 }], cpu);
    expect(rows).toEqual([
      { timestamp: 100_000, cpu: 25, iowait: null },
      { timestamp: 160_000, cpu: null, iowait: null },
    ]);
    expect(rrdHasData(rows, cpu)).toBe(true);
    expect(rrdHasData(rows.slice(1), cpu)).toBe(false);
  });
});

describe("RRD sources", () => {
  // Cluster events invalidate ["clusters", ...]; Proxmox's history is polled instead.
  it.each([
    ["node", nodeRRDSource("c1", "pve-01")],
    ["vm", guestRRDSource("c1", "g1", true)],
    ["container", guestRRDSource("c1", "g1", false)],
    ["storage", storageRRDSource("c1", "s1")],
  ])("keeps a %s's key out of the event-invalidated prefix", (_, source) => {
    expect(source.queryKey[0]).not.toBe("clusters");
  });
});

describe("ProxmoxHistoryPanel", () => {
  it("reads nothing while collapsed, then the chosen timeframe and consolidation", async () => {
    vi.mocked(apiClient.list).mockReset().mockResolvedValue([]);
    const user = userEvent.setup();
    renderWithProviders(
      <ProxmoxHistoryPanel
        source={nodeRRDSource("c1", "pve-01")}
        charts={NODE_RRD_CHARTS}
      />,
    );
    expect(apiClient.list).not.toHaveBeenCalled();

    await user.click(screen.getByRole("button", { name: /show/i }));
    await user.click(screen.getByRole("button", { name: "Week" }));
    await user.click(screen.getByRole("button", { name: "Maximum" }));
    await waitFor(() => {
      expect(apiClient.list).toHaveBeenLastCalledWith(
        "/api/v1/clusters/c1/nodes/pve-01/rrddata?timeframe=week&cf=MAX",
      );
    });
  });

  it("draws a storage's Usage from the pool's rrddata", async () => {
    vi.mocked(apiClient.list)
      .mockReset()
      .mockResolvedValue([{ time: 100, total: 1000, used: 250 }]);
    const user = userEvent.setup();
    renderWithProviders(
      <ProxmoxHistoryPanel
        source={storageRRDSource("c1", "s1")}
        charts={STORAGE_RRD_CHARTS}
      />,
    );
    await user.click(screen.getByRole("button", { name: /show/i }));
    await waitFor(() => {
      expect(apiClient.list).toHaveBeenCalledWith(
        "/api/v1/clusters/c1/storage/s1/rrddata?timeframe=hour&cf=AVERAGE",
      );
    });
    expect(await screen.findByTestId("rrd-chart-usage")).toBeInTheDocument();
    expect(
      screen.queryByText("No data in this range."),
    ).not.toBeInTheDocument();
  });

  it("shows a paused read as paused, not as a failure", async () => {
    onlineManager.setOnline(false);
    try {
      const user = userEvent.setup();
      renderWithProviders(
        <ProxmoxHistoryPanel
          source={nodeRRDSource("c2", "pve-01")}
          charts={NODE_RRD_CHARTS}
        />,
      );
      await user.click(screen.getByRole("button", { name: /show/i }));
      expect(await screen.findByText(/is paused/)).toBeInTheDocument();
      expect(screen.queryByText(/Could not load/)).not.toBeInTheDocument();
    } finally {
      onlineManager.setOnline(true);
    }
  });
});
