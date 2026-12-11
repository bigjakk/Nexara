import { beforeEach, describe, expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";
import { renderWithProviders } from "@/test/test-utils";
import { setupUser } from "@/test/user";
import { grantPermissions } from "@/test/permissions";
import { apiClient } from "@/lib/api-client";
import { CephFSCreateButton } from "./CephFSCreateDialog";
import type { CephMDS } from "../types/ceph";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

const CLUSTER = "cccccccc-0000-0000-0000-000000000005";
const mds = (state: string): CephMDS => ({
  name: "pve-01",
  host: "pve-01",
  addr: "",
  state,
  standby_replay: false,
  service: true,
  direxists: true,
});

beforeEach(() => {
  vi.resetAllMocks();
  grantPermissions("view:ceph", "manage:ceph");
  vi.mocked(apiClient.post).mockResolvedValue({ status: "dispatched" });
});

// Proxmox's dialog starts with the name cephfs, 128 PGs and Add as storage ticked.
describe("the Create CephFS dialog", () => {
  it("posts Proxmox's defaults when a standby metadata server exists", async () => {
    const user = setupUser();
    renderWithProviders(
      <CephFSCreateButton clusterId={CLUSTER} servers={[mds("up:standby")]} />,
    );

    await user.click(screen.getByRole("button", { name: "Create CephFS" }));
    await user.click(
      await screen.findByRole("button", { name: "Create CephFS" }),
    );

    expect(apiClient.post).toHaveBeenCalledWith(
      `/api/v1/clusters/${CLUSTER}/ceph/fs`,
      { name: "cephfs", pg_num: 128, "add-storage": true },
    );
  });

  it("says a standby is needed and sends nothing without one", async () => {
    const user = setupUser();
    renderWithProviders(
      <CephFSCreateButton clusterId={CLUSTER} servers={[mds("up:active")]} />,
    );

    await user.click(screen.getByRole("button", { name: "Create CephFS" }));

    expect(await screen.findByText(/on standby/)).toBeVisible();
    expect(
      (await screen.findAllByRole("button", { name: "Create CephFS" })).at(-1),
    ).toBeDisabled();
    expect(apiClient.post).not.toHaveBeenCalled();
  });
});
