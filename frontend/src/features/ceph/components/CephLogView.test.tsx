import { describe, it, expect, vi, beforeEach } from "vitest";
import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { renderWithProviders } from "@/test/test-utils";
import { CephLogView } from "./CephLogView";

const useCephLog = vi.fn();
vi.mock("../api/ceph-queries", () => ({
  useCephLog: (...a: unknown[]) => useCephLog(...a) as unknown,
}));
vi.mock("@/features/clusters/api/cluster-queries", () => ({
  useClusterNodes: () => ({ data: [{ name: "pve-01" }, { name: "pve-02" }] }),
}));

const page = (lines: number[], total: number) => ({
  data: {
    node: "pve-01",
    total,
    lines: lines.map((n) => ({ n, t: `line ${String(n)}` })),
  },
  isLoading: false,
  isFetching: false,
  isSuccess: true,
  isError: false,
  isPaused: false,
  error: null,
  refetch: vi.fn(),
});

// The newest page is asked for with no start and labelled from the line numbers
// it holds; Previous steps from its first line, so the pages do not overlap;
// Last returns to "newest".
describe("CephLogView", () => {
  beforeEach(() => {
    useCephLog.mockReset();
    useCephLog.mockReturnValue(page([503, 504], 1002));
  });

  it("labels and steps from the lines the server returned", async () => {
    const user = userEvent.setup();
    renderWithProviders(<CephLogView clusterId="c1" />);
    expect(screen.getByText("503–504 of 1,002 lines")).toBeInTheDocument();
    expect(useCephLog).toHaveBeenLastCalledWith("c1", {
      node: undefined,
      start: undefined,
      limit: 500,
    });

    await user.click(screen.getByRole("button", { name: "Previous page" }));
    expect(useCephLog).toHaveBeenLastCalledWith("c1", {
      node: undefined,
      start: 2,
      limit: 500,
    });

    await user.click(screen.getByRole("button", { name: "Last page" }));
    expect(useCephLog).toHaveBeenLastCalledWith("c1", {
      node: undefined,
      start: undefined,
      limit: 500,
    });
  });
});
