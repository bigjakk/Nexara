import { expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import { createTestQueryClient, renderWithProviders } from "@/test/test-utils";
import { apiClient } from "@/lib/api-client";
import { PBSTaskDialog } from "./PBSTaskDialog";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

const UPID =
  "UPID:pbs01:0000A1B2:00C0FFEE:00000001:66F1A2B3:prune:datastore01:nexara@pbs!token01:";

// A task already over at the dialog's first read (a dry run, a quick prune)
// has ended all the same: the server's reads are redone, once.
it("redoes the server's reads for a task over before its first read", async () => {
  vi.mocked(apiClient.get).mockResolvedValue({
    upid: UPID,
    status: "stopped",
    exitstatus: "OK",
    type: "prune",
    starttime: 0x66f1a2b3,
    endtime: 0x66f1a2b5,
  });
  vi.mocked(apiClient.page).mockResolvedValue({
    items: [{ n: 1, t: "TASK OK" }],
    total: 1,
    // read with test_status: the worker is already gone
    active: false,
  } as never);
  const client = createTestQueryClient();
  const invalidate = vi.spyOn(client, "invalidateQueries");

  renderWithProviders(
    <PBSTaskDialog
      pbsId="pbs-1"
      upid={UPID}
      title="Prune datastore01"
      canStop={false}
      onClose={vi.fn()}
    />,
    { client },
  );

  expect(await screen.findByText("TASK OK")).toBeInTheDocument();
  await waitFor(() => {
    expect(invalidate).toHaveBeenCalledWith({
      queryKey: ["pbs-servers", "pbs-1"],
    });
  });
  await waitFor(() => {
    expect(apiClient.get).toHaveBeenCalledTimes(2);
  });
  expect(invalidate).toHaveBeenCalledTimes(1);
});
