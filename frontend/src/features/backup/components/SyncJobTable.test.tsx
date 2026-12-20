import { expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";
import { renderWithProviders } from "@/test/test-utils";
import { apiClient } from "@/lib/api-client";
import type { PBSSyncJob } from "../types/backup";
import { SyncJobTable } from "./SyncJobTable";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

const job: PBSSyncJob = {
  id: "row-1",
  pbs_server_id: "pbs-1",
  job_id: "s-0000000a-0001",
  store: "datastore01",
  remote: "remote01",
  remote_store: "datastore02",
  schedule: "hourly",
  last_run_state: "",
  next_run: 0,
  comment: "",
  last_seen_at: "",
  created_at: "",
  updated_at: "",
  config: { id: "s-0000000a-0001", "remove-vanished": true },
  last_run_endtime: 0,
  last_run_upid: "",
};

// A run of a job with remove-vanished deletes backups, which takes
// delete:backup: without it Run now is shut, and says why.
it.each([
  [true, false],
  [false, true],
])("with delete:backup %s, Run now is shut: %s", async (canDelete, shut) => {
  vi.mocked(apiClient.get).mockResolvedValue({ version: "4.2", release: "14" });
  renderWithProviders(
    <SyncJobTable
      jobs={[job]}
      pbsId="pbs-1"
      canRun
      canManage
      canDelete={canDelete}
    />,
  );
  const run = await screen.findByRole("button", {
    name: "Run sync job s-0000000a-0001",
  });
  if (shut) {
    expect(run).toBeDisabled();
    expect(run.parentElement?.getAttribute("title")).toContain("delete:backup");
  } else {
    expect(run).toBeEnabled();
  }
});

// The way PBS words it in its sync, verify and prune views alike.
it("shows how long the last run took as PBS does", async () => {
  vi.mocked(apiClient.get).mockResolvedValue({ version: "4.2", release: "14" });
  const start = 0x66f00000;
  const upid = `UPID:pbs-01:0000ABCD:00012345:00000000:${start.toString(16).toUpperCase()}:syncjob:datastore01:alice@pbs:`;
  renderWithProviders(
    <SyncJobTable
      jobs={[{ ...job, last_run_endtime: start + 3725, last_run_upid: upid }]}
      pbsId="pbs-1"
      canRun
      canManage
      canDelete
    />,
  );
  expect(await screen.findByText("1h 2m 5s")).toBeInTheDocument();
});
