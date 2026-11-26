import { beforeEach, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import { renderWithProviders } from "@/test/test-utils";
import { fill, setupUser } from "@/test/user";
import { apiClient } from "@/lib/api-client";
import { PoolEditDialog } from "./PoolEditDialog";
import type { CephPool } from "../types/ceph";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);
vi.mock("sonner", async () => (await import("@/test/mocks")).sonnerMock());

const POOL: CephPool = {
  pool_name: "store01",
  pool: 2,
  size: 3,
  min_size: 2,
  pg_num: 32,
  pg_autoscale_mode: "on",
  crush_rule: 0,
  crush_rule_name: "replicated_rule",
  type: "replicated",
  bytes_used: 0,
  percent_used: 0,
};

beforeEach(() => {
  vi.clearAllMocks();
  vi.mocked(apiClient.list).mockResolvedValue([{ name: "replicated_rule" }]);
});

// The dialog diffs against the status read it opened with, not the list row:
// the list's PG count is older than the read, and the read is what Proxmox's
// window loads. Clearing the ratio is the one change, and it goes as 0.
it("edits from the pool's status read and sends only the change", async () => {
  vi.mocked(apiClient.get).mockResolvedValue({
    name: "store01",
    id: 2,
    size: 3,
    min_size: 2,
    pg_num: 64,
    pgp_num: 64,
    crush_rule_name: "replicated_rule",
    pg_autoscale_mode: "on",
    target_size_ratio: 0.1,
  });
  vi.mocked(apiClient.put).mockResolvedValue({ status: "dispatched" });
  const onClose = vi.fn();
  const user = setupUser();
  renderWithProviders(
    <PoolEditDialog clusterId="c1" pool={POOL} onClose={onClose} />,
  );

  expect(await screen.findByLabelText("# of PGs")).toHaveValue(64);
  fill(screen.getByLabelText("Target ratio"), "");
  await user.click(screen.getByRole("button", { name: "Save" }));

  await waitFor(() => {
    expect(onClose).toHaveBeenCalled();
  });
  expect(apiClient.get).toHaveBeenCalledWith(
    "/api/v1/clusters/c1/ceph/pools/store01/status",
  );
  expect(apiClient.put).toHaveBeenCalledWith(
    "/api/v1/clusters/c1/ceph/pools/store01",
    { target_size_ratio: 0 },
  );
});
