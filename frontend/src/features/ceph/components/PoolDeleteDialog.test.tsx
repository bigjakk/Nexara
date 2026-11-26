import { beforeEach, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import { renderWithProviders } from "@/test/test-utils";
import { fill, setupUser } from "@/test/user";
import { apiClient } from "@/lib/api-client";
import { PoolDeleteDialog } from "./PoolDeleteDialog";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);
vi.mock("sonner", async () => (await import("@/test/mocks")).sonnerMock());

beforeEach(() => {
  vi.clearAllMocks();
  vi.mocked(apiClient.delete).mockResolvedValue({ status: "dispatched" });
});

// Proxmox's Destroy takes the name typed and always sends remove_storages=1;
// without it the pool's pveceph-managed storage is left behind.
it("destroys once the name is typed, removing the pool's storages", async () => {
  const onClose = vi.fn();
  const user = setupUser();
  renderWithProviders(
    <PoolDeleteDialog
      clusterId="c1"
      poolName="store01"
      open
      onClose={onClose}
    />,
  );
  const destroy = screen.getByRole("button", { name: "Destroy pool" });
  expect(destroy).toBeDisabled();
  expect(
    screen.getByRole("checkbox", {
      name: "Also remove the storages that use this pool",
    }),
  ).toBeChecked();

  fill(screen.getByLabelText(/to confirm/), "store01");
  await user.click(destroy);

  await waitFor(() => {
    expect(onClose).toHaveBeenCalled();
  });
  expect(apiClient.delete).toHaveBeenCalledWith(
    "/api/v1/clusters/c1/ceph/pools/store01?remove_storages=1",
  );
});
