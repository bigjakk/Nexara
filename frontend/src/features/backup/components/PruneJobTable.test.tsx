import { beforeEach, expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";
import { renderWithProviders } from "@/test/test-utils";
import { setupUser } from "@/test/user";
import { apiClient } from "@/lib/api-client";
import type { PBSPruneJob } from "../types/backup";
import { PruneJobTable } from "./PruneJobTable";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

const ID = "s-0000000a-0001";
const UPID =
  "UPID:pbs01:0000A1B2:00C0FFEE:00000001:66F1A2B3:prunejob:datastore01:nexara@pbs!token01:";
const job: PBSPruneJob = {
  id: ID,
  store: "datastore01",
  ns: "ns01",
  "max-depth": 0,
  schedule: "daily",
  disable: true,
  "keep-last": 5,
};

beforeEach(() => {
  vi.clearAllMocks();
});

// Run now is a real prune, so it asks first, naming where it prunes; PBS runs
// a disabled job too, and the task it answers opens in the task dialog.
it("runs a prune job once confirmed and opens its task", async () => {
  const user = setupUser();
  vi.mocked(apiClient.post).mockResolvedValue({ upid: UPID });
  vi.mocked(apiClient.get).mockImplementation((path: string) =>
    Promise.resolve(
      path.includes("/tasks/")
        ? { upid: UPID, status: "running", type: "prunejob", starttime: 0 }
        : { version: "4.2", release: "14", repoid: "0123abcd", status: null },
    ),
  );
  vi.mocked(apiClient.page).mockResolvedValue({ items: [], total: 0 });
  renderWithProviders(
    <PruneJobTable
      jobs={[job]}
      pbsId="pbs-1"
      failed={false}
      canRun
      canManage
      canDelete
      canStop
    />,
  );

  await user.click(screen.getByRole("button", { name: `Run prune job ${ID}` }));
  expect(apiClient.post).not.toHaveBeenCalled();
  expect(
    screen.getByText(/prunes namespace ns01 of datastore01 alone,/),
  ).toBeInTheDocument();
  await user.click(screen.getByRole("button", { name: "Run now" }));

  expect(apiClient.post).toHaveBeenCalledWith(
    `/api/v1/pbs-servers/pbs-1/prune-jobs/${ID}/run`,
  );
  expect(
    await screen.findByRole("dialog", { name: `Prune job ${ID}` }),
  ).toBeInTheDocument();
  expect(screen.getByText(UPID)).toBeInTheDocument();
});
