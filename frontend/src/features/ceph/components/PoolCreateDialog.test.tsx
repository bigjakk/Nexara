import { beforeEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor, within } from "@testing-library/react";
import { renderWithProviders } from "@/test/test-utils";
import { grantPermissions } from "@/test/permissions";
import { fill, setupUser } from "@/test/user";
import { apiClient, ApiClientError } from "@/lib/api-client";
import { PoolCreateDialog } from "./PoolCreateDialog";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);
vi.mock("sonner", async () => (await import("@/test/mocks")).sonnerMock());

beforeEach(() => {
  vi.clearAllMocks();
  vi.mocked(apiClient.list).mockResolvedValue([
    { name: "replicated_rule" },
    { name: "hdd_rule" },
  ]);
  vi.mocked(apiClient.post).mockResolvedValue({ status: "dispatched" });
});

describe("PoolCreateDialog", () => {
  // Creating a pool takes manage:ceph on the cluster; view:ceph shows the tab.
  it.each([
    { perms: ["view:ceph"], can: false },
    { perms: ["view:ceph", "manage:ceph"], can: true },
  ])(
    "offers Create pool only to a role that may create one: $perms",
    ({ perms, can }) => {
      grantPermissions(...perms);
      renderWithProviders(<PoolCreateDialog clusterId="c1" osdCount={3} />);
      expect(
        screen.queryByRole("button", { name: "Create pool" }) !== null,
      ).toBe(can);
    },
  );

  // Proxmox's Create window: Size and Min. Size from the cluster's defaults
  // (3 and 2 when they cannot be read), the autoscaler on, Add as Storage
  // ticked and the first CRUSH rule. Nexara sent name, size and pg_num only.
  it.each([
    {
      name: "the cluster's defaults",
      read: { size: 4, min_size: 3 },
      size: 4,
      minSize: 3,
    },
    {
      name: "3 and 2 when they cannot be read",
      read: null,
      size: 3,
      minSize: 2,
    },
  ])("creates as Proxmox does, with $name", async ({ read, size, minSize }) => {
    grantPermissions("view:ceph", "manage:ceph");
    if (read === null) {
      vi.mocked(apiClient.get).mockRejectedValue(
        new ApiClientError(502, { error: "bad_gateway", message: "no" }),
      );
    } else {
      vi.mocked(apiClient.get).mockResolvedValue(read);
    }
    const user = setupUser();
    renderWithProviders(<PoolCreateDialog clusterId="c1" osdCount={3} />);
    await user.click(screen.getByRole("button", { name: "Create pool" }));
    const dialog = await screen.findByRole("dialog");
    fill(await within(dialog).findByLabelText("Name"), "pool01");
    expect(
      within(dialog).queryByText(
        "Couldn't read the cluster's pool defaults; using 3 and 2.",
      ) !== null,
    ).toBe(read === null);
    await waitFor(() => {
      expect(within(dialog).getByLabelText("CRUSH rule")).toHaveTextContent(
        "replicated_rule",
      );
    });
    await user.click(
      within(dialog).getByRole("button", { name: "Create pool" }),
    );

    await waitFor(() => {
      expect(apiClient.post).toHaveBeenCalledTimes(1);
    });
    expect(apiClient.get).toHaveBeenCalledWith(
      "/api/v1/clusters/c1/ceph/pool-defaults",
    );
    expect(apiClient.post).toHaveBeenCalledWith(
      "/api/v1/clusters/c1/ceph/pools",
      {
        name: "pool01",
        size,
        min_size: minSize,
        pg_num: 128,
        pg_autoscale_mode: "on",
        crush_rule_name: "replicated_rule",
        add_storages: true,
      },
    );
  });
});
