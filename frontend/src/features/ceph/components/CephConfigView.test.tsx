import { describe, it, expect, vi } from "vitest";
import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { renderWithProviders } from "@/test/test-utils";
import { usePermissions } from "@/hooks/usePermissions";
import { CephConfigView } from "./CephConfigView";

const ok = (data: unknown) => ({
  data,
  isLoading: false,
  isSuccess: true,
  isError: false,
  isPaused: false,
  error: null,
  refetch: vi.fn(),
});

vi.mock("@/hooks/usePermissions", () => ({
  usePermissions: vi.fn(() => ({ canManage: () => true })),
}));

const rawRead = vi.hoisted(() => vi.fn());

vi.mock("../api/ceph-queries", () => ({
  useCephConfigRaw: (...args: unknown[]) =>
    ok((rawRead(...args), { text: "[global]\n\tkey = (set)\n" })),
  useCephCrushMap: () => ok({ text: "device 0 osd.0\n" }),
  useCephConfigDB: () =>
    ok([
      {
        section: "global",
        name: "osd_max_backfills",
        value: "2",
        can_update_at_runtime: true,
        masked: false,
      },
      {
        section: "mgr",
        name: "mgr/influx/password",
        value: "",
        can_update_at_runtime: false,
        masked: true,
      },
    ]),
}));

// ceph.conf shows first; the database shows a hidden credential as Hidden, never
// as an empty setting, and filters by name; the CRUSH map is its own view.
describe("CephConfigView", () => {
  it("shows the file, the database and the CRUSH map", async () => {
    const user = userEvent.setup();
    renderWithProviders(<CephConfigView clusterId="c1" />);
    expect(screen.getByText(/key = \(set\)/)).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Database" }));
    expect(screen.getByText("Hidden")).toBeInTheDocument();
    expect(screen.getByText("2")).toBeInTheDocument();
    await user.type(
      screen.getByLabelText("Filter by section or name"),
      "influx",
    );
    expect(screen.queryByText("osd_max_backfills")).not.toBeInTheDocument();
    expect(screen.getByText("mgr/influx/password")).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "CRUSH map" }));
    expect(screen.getByText(/device 0 osd.0/)).toBeInTheDocument();
  });

  it("offers only the CRUSH map without manage:ceph", () => {
    rawRead.mockClear();
    vi.mocked(usePermissions).mockReturnValueOnce({
      canManage: () => false,
    } as unknown as ReturnType<typeof usePermissions>);
    renderWithProviders(<CephConfigView clusterId="c1" />);
    expect(screen.queryByRole("button", { name: "File" })).toBeNull();
    expect(screen.getByText(/device 0 osd.0/)).toBeInTheDocument();
    // ceph.conf is not read for the CRUSH view: it would be a hidden 403.
    expect(rawRead).toHaveBeenCalledWith("c1", false);
    expect(rawRead.mock.calls.filter((c) => c[1] === true)).toEqual([]);
  });
});
