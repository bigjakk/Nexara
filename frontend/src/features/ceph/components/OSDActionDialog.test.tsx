import { beforeEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import { renderWithProviders } from "@/test/test-utils";
import { setupUser } from "@/test/user";
import { apiClient, ApiClientError } from "@/lib/api-client";
import { OSDActionDialog } from "./OSDActionDialog";
import { API_HINT } from "../lib/ceph-safety";
import type {
  CephOSD,
  CephOSDPreflight,
  CephSafetyReport,
} from "../types/ceph";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

const CLUSTER = "cccccccc-0000-0000-0000-000000000005";
const OSD = {
  id: 3,
  name: "osd.3",
  host: "pve-01",
  up: 1,
  in: 1,
} as unknown as CephOSD;

function preflight(ceph_safety: CephSafetyReport) {
  return {
    osd_id: 3,
    action: "stop",
    disruptive: true,
    severity: "ok",
    osds_total: 3,
    osds_serving: 3,
    osds_serving_after: 2,
    hosts_serving: 3,
    hosts_serving_after: 2,
    max_pool_size: 3,
    max_pool_min_size: 2,
    pools: [],
    warnings: [],
    ceph_safety,
  } satisfies CephOSDPreflight;
}

describe("OSDActionDialog and Ceph's verdict", () => {
  beforeEach(() => {
    vi.resetAllMocks();
  });

  it("holds the plain Stop while Ceph says no, and sends the override only once it is acknowledged", async () => {
    vi.mocked(apiClient.get).mockResolvedValue(
      preflight({
        asked: true,
        safe: false,
        status: "12 PGs would go inactive",
      }),
    );
    vi.mocked(apiClient.post).mockResolvedValue({ status: "dispatched" });
    const user = setupUser();
    renderWithProviders(
      <OSDActionDialog
        clusterId={CLUSTER}
        osd={OSD}
        action="stop"
        onClose={() => undefined}
      />,
    );

    expect(await screen.findByText("12 PGs would go inactive")).toBeVisible();
    expect(screen.getByRole("button", { name: "Stop" })).toBeDisabled();
    const anyway = screen.getByRole("button", { name: "Stop anyway" });
    expect(anyway).toBeDisabled();

    await user.click(screen.getByRole("checkbox"));
    await user.click(anyway);

    await waitFor(() => {
      expect(apiClient.post).toHaveBeenCalledWith(
        expect.stringContaining("/osds/3/stop"),
        { override_ceph_safety: true },
      );
    });
  });

  it("offers the same override when the refusal comes at click time", async () => {
    vi.mocked(apiClient.get).mockResolvedValue(
      preflight({ asked: true, safe: true }),
    );
    vi.mocked(apiClient.post).mockRejectedValueOnce(
      new ApiClientError(409, {
        error: "ceph_not_ok_to_stop",
        message: `Ceph says it is not safe to stop osd.3: no.${API_HINT}`,
      }),
    );
    const user = setupUser();
    renderWithProviders(
      <OSDActionDialog
        clusterId={CLUSTER}
        osd={OSD}
        action="stop"
        onClose={() => undefined}
      />,
    );

    await user.click(await screen.findByRole("button", { name: "Stop" }));

    expect(await screen.findByText(/Ceph says it is not safe/)).toBeVisible();
    expect(screen.queryByText(/override_ceph_safety/)).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Stop anyway" })).toBeDisabled();
    expect(vi.mocked(apiClient.post).mock.calls[0]?.[1]).toEqual({});
  });
});
