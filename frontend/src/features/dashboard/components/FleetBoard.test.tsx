import { beforeEach, describe, it, expect } from "vitest";
import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { renderWithProviders } from "@/test/test-utils";
import { makeCluster, makeNode, makeVM } from "@/test/cluster.fixtures";
import { useFleetStore } from "@/stores/fleet-store";
import type { AggregatedMetrics, VmLiveMetric } from "@/types/ws";
import { FleetBoard } from "./FleetBoard";
import type { DashboardData } from "../api/dashboard-queries";

/** Clusters cluster01.., each with one node pve-0N holding guest linux0N. */
function estate(count: number): DashboardData {
  const ns = Array.from({ length: count }, (_, i) => String(i + 1));
  return {
    clusters: ns.map((n) => ({
      cluster: makeCluster({ id: `c${n}`, name: `cluster0${n}` }),
      storageTotalBytes: 0,
      storageUsedBytes: 0,
    })),
    nodesByCluster: new Map(
      ns.map((n) => [`c${n}`, [makeNode({ id: `n${n}`, name: `pve-0${n}` })]]),
    ),
    vmsByCluster: new Map(
      ns.map((n) => [
        `c${n}`,
        [
          makeVM({
            id: `v${n}`,
            node_id: `n${n}`,
            vmid: 100 + Number(n),
            name: `linux0${n}`,
          }),
        ],
      ]),
    ),
  } as unknown as DashboardData;
}

describe("FleetBoard", () => {
  beforeEach(() => {
    useFleetStore.setState({ open: {} });
  });

  it("opens a lone cluster: its nodes, and a linked cell per guest", () => {
    renderWithProviders(<FleetBoard data={estate(1)} metrics={new Map()} />);

    expect(screen.getByRole("link", { name: "cluster01" })).toHaveAttribute(
      "href",
      "/clusters/c1",
    );
    expect(screen.getByRole("link", { name: /pve-01/ })).toHaveAttribute(
      "href",
      "/clusters/c1/nodes/n1",
    );
    expect(
      screen.getByRole("link", { name: "101 linux01, running" }),
    ).toHaveAttribute("href", "/inventory/vm/c1/v1");
  });

  it("starts several clusters closed, naming a hot node, and remembers one opened", async () => {
    const metrics = new Map([
      [
        "c1",
        {
          nodeMetrics: new Map([
            ["n1", { cpuPercent: 10, memPercent: 82 } as VmLiveMetric],
          ]),
          vmMetrics: new Map(),
        } as AggregatedMetrics,
      ],
    ]);
    renderWithProviders(<FleetBoard data={estate(2)} metrics={metrics} />);

    expect(screen.queryByRole("link", { name: /pve-01/ })).toBeNull();
    expect(screen.getByText("pve-01 at 82% memory")).toBeInTheDocument();

    await userEvent.click(
      screen.getByRole("button", { name: "Nodes of cluster01" }),
    );

    expect(screen.getByRole("link", { name: /pve-01/ })).toBeInTheDocument();
    expect(screen.queryByText("pve-01 at 82% memory")).toBeNull();
    expect(screen.queryByRole("link", { name: /pve-02/ })).toBeNull();
    expect(useFleetStore.getState().open).toEqual({ c1: true });
  });

  it("opens a cluster on a click anywhere on its row, but not on its link", async () => {
    renderWithProviders(<FleetBoard data={estate(2)} metrics={new Map()} />);

    await userEvent.click(screen.getByRole("link", { name: "cluster01" }));
    expect(useFleetStore.getState().open).toEqual({});

    const [firstRowText] = screen.getAllByText("1 node");
    await userEvent.click(firstRowText as HTMLElement);
    expect(useFleetStore.getState().open).toEqual({ c1: true });
    expect(screen.getByRole("link", { name: /pve-01/ })).toBeInTheDocument();
  });
});
