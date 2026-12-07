import { describe, it, expect, vi, beforeEach } from "vitest";
import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { renderWithProviders } from "@/test/test-utils";
import { formatTimestamp } from "@/lib/format";
import { ApiClientError } from "@/lib/api-client";
import type { CephStatus } from "@/features/ceph/types/ceph";
import { ClusterCephTab } from "./ClusterCephTab";

const mockUseCephStatus = vi.fn();
const mockUseCephOSDs = vi.fn();
const mockUseCephPools = vi.fn();
const mockUseCephMonitors = vi.fn();
const mockUseCephManagers = vi.fn();
const mockUseCephMDS = vi.fn();
const mockUseCephFS = vi.fn();
const mockUseCephCrushRules = vi.fn();
const mockUseCephMetadata = vi.fn();

vi.mock("@/features/ceph/api/ceph-queries", () => ({
  useCephStatus: (...args: unknown[]) => mockUseCephStatus(...args) as unknown,
  useCephOSDs: (...args: unknown[]) => mockUseCephOSDs(...args) as unknown,
  useCephPools: (...args: unknown[]) => mockUseCephPools(...args) as unknown,
  useCephMonitors: (...args: unknown[]) =>
    mockUseCephMonitors(...args) as unknown,
  useCephManagers: (...args: unknown[]) =>
    mockUseCephManagers(...args) as unknown,
  useCephMDS: (...args: unknown[]) => mockUseCephMDS(...args) as unknown,
  useCephFS: (...args: unknown[]) => mockUseCephFS(...args) as unknown,
  useCephCrushRules: (...args: unknown[]) =>
    mockUseCephCrushRules(...args) as unknown,
  useCephMetadata: (...args: unknown[]) =>
    mockUseCephMetadata(...args) as unknown,
  // The status panel's Mute and Unmute; nothing here presses them.
  useCephHealthMute: () => ({ mutateAsync: vi.fn(), isPending: false }),
}));

// Recharts needs a laid-out container jsdom never gives it, and the chart is
// not what these tests are about.
vi.mock("@/features/ceph/components/CephMetricsChart", () => ({
  CephMetricsChart: () => <div data-testid="ceph-metrics-chart" />,
}));

/**
 * A query result in whatever state the test needs. The defaults spell out the
 * whole settled-pending shape rather than only the fields the component reads
 * today, so a guard rewritten in terms of `status` or `isPending` still meets
 * a realistic fake instead of a silently falsy `undefined`.
 */
function queryResult(overrides: Record<string, unknown> = {}) {
  return {
    data: undefined,
    status: "pending",
    fetchStatus: "idle",
    isPending: true,
    isSuccess: false,
    isLoading: false,
    isFetching: false,
    isPaused: false,
    isError: false,
    error: null,
    refetch: vi.fn(),
    ...overrides,
  };
}

/** A query that failed with `error` and has no data to fall back on. */
function failedResult(error: unknown) {
  return queryResult({
    status: "error",
    isPending: false,
    isError: true,
    error,
  });
}

/** Puts the five non-status queries in a settled, empty state. */
function settleSupportingQueries() {
  const empty = queryResult({
    data: [],
    status: "success",
    isPending: false,
    isSuccess: true,
  });
  mockUseCephOSDs.mockReturnValue(empty);
  mockUseCephPools.mockReturnValue(empty);
  mockUseCephMonitors.mockReturnValue(empty);
  mockUseCephManagers.mockReturnValue(empty);
  mockUseCephMDS.mockReturnValue(empty);
  mockUseCephFS.mockReturnValue(empty);
  mockUseCephCrushRules.mockReturnValue(empty);
  mockUseCephMetadata.mockReturnValue(queryResult());
}

/** Fixed so the banner's rendered age is deterministic. */
const STALE_AT = new Date("2026-09-06T12:34:56").getTime();

const healthyStatus: CephStatus = {
  health: { status: "HEALTH_OK", checks: [] },
  pgmap: {
    bytes_used: 1024,
    bytes_avail: 2048,
    bytes_total: 3072,
    read_bytes_sec: 0,
    write_bytes_sec: 0,
    read_op_per_sec: 0,
    write_op_per_sec: 0,
    num_pgs: 129,
  },
  osdmap: {
    num_osds: 6,
    num_up_osds: 6,
    num_in_osds: 6,
    full: false,
    nearfull: false,
  },
  monmap: { num_mons: 3 },
  quorum_names: [],
};

function succeededResult(data: CephStatus) {
  return queryResult({
    data,
    status: "success",
    isPending: false,
    isSuccess: true,
  });
}

beforeEach(() => {
  vi.clearAllMocks();
  settleSupportingQueries();
});

describe("ClusterCephTab", () => {
  it("renders the loading skeleton while the status query is loading", () => {
    mockUseCephStatus.mockReturnValue(
      queryResult({
        isLoading: true,
        isFetching: true,
        fetchStatus: "fetching",
      }),
    );

    renderWithProviders(<ClusterCephTab clusterId="test-cluster-id" />);

    expect(
      screen.getByRole("status", { name: "Loading Ceph status" }),
    ).toBeInTheDocument();
  });

  it.each([404, 500, 502])(
    "shows the Ceph is not available notice with the server's message on a %i",
    (httpStatus) => {
      mockUseCephStatus.mockReturnValue(
        failedResult(
          new ApiClientError(httpStatus, {
            error: "internal_server_error",
            message: "Failed to connect to Proxmox",
          }),
        ),
      );

      renderWithProviders(<ClusterCephTab clusterId="test-cluster-id" />);

      expect(screen.getByText("Ceph is not available")).toBeInTheDocument();
      // 404/500/502 all mean "no Ceph status", but mapProxmoxError gives an
      // unreachable cluster and a Proxmox-side error the same 502, so the
      // message is the operator's only way to tell them apart.
      expect(
        screen.getByText("Failed to connect to Proxmox"),
      ).toBeInTheDocument();
    },
  );

  it("does not blame connectivity for a 403 from the view:ceph check", () => {
    mockUseCephStatus.mockReturnValue(
      failedResult(
        new ApiClientError(403, {
          error: "forbidden",
          message: "Insufficient permissions",
        }),
      ),
    );

    renderWithProviders(<ClusterCephTab clusterId="test-cluster-id" />);

    expect(screen.getByText("Could not load Ceph status")).toBeInTheDocument();
    expect(screen.getByText("Insufficient permissions")).toBeInTheDocument();
    expect(screen.queryByText(/connectivity/i)).not.toBeInTheDocument();
  });

  it("names the status in the Ceph is not available notice when the body carried no message", () => {
    mockUseCephStatus.mockReturnValue(
      failedResult(new ApiClientError(502, { error: "unknown", message: "" })),
    );

    renderWithProviders(<ClusterCephTab clusterId="test-cluster-id" />);

    expect(screen.getByText("HTTP 502")).toBeInTheDocument();
  });

  // TanStack keeps the last good `data` through a failed refetch, so the error
  // branches must not take over a dashboard the operator is already reading.
  it("keeps the dashboard up when a refresh fails but data is still held", () => {
    mockUseCephStatus.mockReturnValue(
      queryResult({
        data: healthyStatus,
        dataUpdatedAt: STALE_AT,
        status: "error",
        isPending: false,
        isError: true,
        error: new ApiClientError(502, {
          error: "internal_server_error",
          message: "Failed to connect to Proxmox",
        }),
      }),
    );

    renderWithProviders(<ClusterCephTab clusterId="test-cluster-id" />);

    expect(
      screen.getByRole("button", { name: /OSDs \(6\)/ }),
    ).toBeInTheDocument();
    expect(screen.queryByText("Ceph is not available")).not.toBeInTheDocument();
    // Exact, not a regex: the age and the ": message" join are one template
    // literal precisely so JSX cannot eat the spacing around them.
    expect(
      screen.getByText(
        `Ceph status as of ${formatTimestamp(STALE_AT)} — the most recent refresh failed: Failed to connect to Proxmox`,
      ),
    ).toBeInTheDocument();
  });

  // The state the blank tab panel was actually in. TanStack derives isLoading
  // as isPending && isFetching, and a paused fetch is not fetching, so a paused
  // retry reports isLoading false, isError false and data undefined together —
  // past all the guards and into the old `if (!status) return null`.
  it("explains a paused retry instead of rendering nothing, and offers no dud Retry", () => {
    mockUseCephStatus.mockReturnValue(
      queryResult({ fetchStatus: "paused", isPaused: true }),
    );

    const { container } = renderWithProviders(
      <ClusterCephTab clusterId="test-cluster-id" />,
    );

    expect(container.innerHTML).not.toBe("");
    expect(screen.getByText("Ceph status is unavailable")).toBeInTheDocument();
    // Names both gates: neither re-renders this tree when it shuts, so a
    // single deduced cause could be stale by the time it is painted.
    expect(
      screen.getByText(/foreground and the browser is online/i),
    ).toBeInTheDocument();
    // Query.fetch() early-returns into continueRetry() while fetchStatus is
    // not "idle", so a button here would issue no request at all.
    expect(
      screen.queryByRole("button", { name: "Retry" }),
    ).not.toBeInTheDocument();
  });

  it("retries from the error card, where fetchStatus is idle", async () => {
    const refetch = vi.fn();
    mockUseCephStatus.mockReturnValue({
      ...failedResult(
        new ApiClientError(502, {
          error: "internal_server_error",
          message: "Failed to connect to Proxmox",
        }),
      ),
      refetch,
    });

    renderWithProviders(<ClusterCephTab clusterId="test-cluster-id" />);

    const button = screen.getByRole("button", { name: "Retry" });
    expect(button).toBeEnabled();
    await userEvent.click(button);
    expect(refetch).toHaveBeenCalledOnce();
  });

  it("names the status in the generic card when the body carried no message", () => {
    mockUseCephStatus.mockReturnValue(
      failedResult(
        new ApiClientError(403, { error: "forbidden", message: "" }),
      ),
    );

    renderWithProviders(<ClusterCephTab clusterId="test-cluster-id" />);

    expect(screen.getByText("Could not load Ceph status")).toBeInTheDocument();
    expect(screen.getByText("HTTP 403")).toBeInTheDocument();
  });

  it("offers a working retry when the query is idle with no data and no error", async () => {
    const refetch = vi.fn();
    mockUseCephStatus.mockReturnValue(queryResult({ refetch }));

    const { container } = renderWithProviders(
      <ClusterCephTab clusterId="test-cluster-id" />,
    );

    expect(container.innerHTML).not.toBe("");
    await userEvent.click(screen.getByRole("button", { name: "Retry" }));
    expect(refetch).toHaveBeenCalledOnce();
  });

  // The 60s poll: fetchState clears `error` and puts a dataless query back to
  // "pending", so without a remembered failure the component drops into its
  // isLoading branch and replaces the notice with skeletons once a minute.
  it("keeps the notice up across a poll instead of flashing skeletons", () => {
    mockUseCephStatus.mockReturnValue(
      failedResult(
        new ApiClientError(502, {
          error: "internal_server_error",
          message: "binary not installed: /usr/bin/ceph-mon",
        }),
      ),
    );

    const { rerender } = renderWithProviders(
      <ClusterCephTab clusterId="test-cluster-id" />,
    );
    expect(screen.getByText("Ceph is not available")).toBeInTheDocument();

    mockUseCephStatus.mockReturnValue(
      queryResult({
        isLoading: true,
        isFetching: true,
        fetchStatus: "fetching",
      }),
    );
    rerender(<ClusterCephTab clusterId="test-cluster-id" />);

    expect(
      screen.queryByRole("status", { name: "Loading Ceph status" }),
    ).toBeNull();
    expect(screen.getByText("Ceph is not available")).toBeInTheDocument();
    expect(
      screen.getByText("binary not installed: /usr/bin/ceph-mon"),
    ).toBeInTheDocument();
    // Keeping the card up makes the mid-fetch window reachable, and a refetch
    // started from there is a no-op — so the control must not invite a click
    // it cannot honour. The label carries the in-flight news instead.
    expect(screen.getByRole("button", { name: "Checking..." })).toBeDisabled();
  });

  it("does not carry a remembered failure onto a different cluster", () => {
    mockUseCephStatus.mockReturnValue(
      failedResult(
        new ApiClientError(502, {
          error: "internal_server_error",
          message: "binary not installed: /usr/bin/ceph-mon",
        }),
      ),
    );

    const { rerender } = renderWithProviders(
      <ClusterCephTab clusterId="cluster-a" />,
    );
    expect(screen.getByText("Ceph is not available")).toBeInTheDocument();

    mockUseCephStatus.mockReturnValue(
      queryResult({
        isLoading: true,
        isFetching: true,
        fetchStatus: "fetching",
      }),
    );
    rerender(<ClusterCephTab clusterId="cluster-b" />);

    // A cluster with no outcome of its own is a genuine first load.
    expect(
      screen.getByRole("status", { name: "Loading Ceph status" }),
    ).toBeInTheDocument();
    expect(screen.queryByText("Ceph is not available")).not.toBeInTheDocument();
  });

  it("forgets the failure once status resolves", () => {
    mockUseCephStatus.mockReturnValue(
      failedResult(
        new ApiClientError(502, {
          error: "internal_server_error",
          message: "Failed to connect to Proxmox",
        }),
      ),
    );

    const { rerender } = renderWithProviders(
      <ClusterCephTab clusterId="test-cluster-id" />,
    );
    expect(screen.getByText("Ceph is not available")).toBeInTheDocument();

    mockUseCephStatus.mockReturnValue(succeededResult(healthyStatus));
    rerender(<ClusterCephTab clusterId="test-cluster-id" />);

    expect(screen.queryByText("Ceph is not available")).not.toBeInTheDocument();
    expect(
      screen.queryByText(/most recent refresh failed/i),
    ).not.toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: /OSDs \(6\)/ }),
    ).toBeInTheDocument();
  });

  it("renders the Ceph dashboard once status resolves", () => {
    mockUseCephStatus.mockReturnValue(succeededResult(healthyStatus));

    renderWithProviders(<ClusterCephTab clusterId="test-cluster-id" />);

    expect(
      screen.getByRole("button", { name: /OSDs \(6\)/ }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: /Monitors \(3\)/ }),
    ).toBeInTheDocument();
    expect(
      screen.queryByText(/last known Ceph status/i),
    ).not.toBeInTheDocument();
  });

  // 12.12: a CephFS with several data pools lists every one (FS.pm data_pools).
  it("lists every data pool of a CephFS", async () => {
    mockUseCephStatus.mockReturnValue(succeededResult(healthyStatus));
    mockUseCephFS.mockReturnValue(
      queryResult({
        data: [
          {
            name: "cephfs",
            metadata_pool: "pool01_metadata",
            data_pool: "pool01_data",
            data_pools: ["pool01_data", "pool01_ec"],
          },
        ],
        status: "success",
        isPending: false,
        isSuccess: true,
      }),
    );

    renderWithProviders(<ClusterCephTab clusterId="test-cluster-id" />);
    await userEvent.click(screen.getByRole("button", { name: /CephFS \(1\)/ }));

    expect(screen.getByText("pool01_data, pool01_ec")).toBeInTheDocument();
  });

  // 12.24: the Overview's Services panel is built from the metadata read.
  it("shows each node's daemons in the Overview's Services panel", () => {
    mockUseCephStatus.mockReturnValue(succeededResult(healthyStatus));
    mockUseCephMetadata.mockReturnValue(
      queryResult({
        data: {
          mon: [{ id: "a@pve-01", name: "a", host: "pve-01", service: true }],
          mgr: [],
          mds: [],
          osd: [],
          nodes: [{ name: "pve-01", parts: ["19", "2", "3"] }],
        },
        status: "success",
        isPending: false,
        isSuccess: true,
      }),
    );

    renderWithProviders(<ClusterCephTab clusterId="test-cluster-id" />);

    expect(screen.getByText("Services")).toBeInTheDocument();
    expect(screen.getByText("pve-01")).toBeInTheDocument();
  });
});
