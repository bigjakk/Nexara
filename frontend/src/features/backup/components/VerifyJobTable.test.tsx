import { beforeEach, expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";
import { createTestQueryClient, renderWithProviders } from "@/test/test-utils";
import { setupUser } from "@/test/user";
import { apiClient } from "@/lib/api-client";
import type { PBSVerifyJob } from "../types/backup";
import { VerifyJobTable } from "./VerifyJobTable";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

const ID = "v-0000000a-0001";
const config = {
  id: ID,
  store: "datastore01",
  ns: "ns01",
  "ignore-verified": true,
  "outdated-after": 30,
  schedule: "daily",
  comment: "old",
};
const job: PBSVerifyJob = {
  id: "row-1",
  pbs_server_id: "pbs-1",
  job_id: ID,
  store: "datastore01",
  schedule: "daily",
  last_run_state: "",
  comment: "old",
  last_seen_at: "",
  created_at: "",
  updated_at: "",
  config,
  last_run_endtime: 0,
  last_run_upid: "",
  next_run: 0,
};

beforeEach(() => {
  vi.clearAllMocks();
});

// Edit reads the job afresh, a cached read notwithstanding, and sends only
// what moved with the digest of the read made as it opened, so PBS refuses
// the change if the job changed since.
it("sends an edit's changed comment with the digest of the read it opened with", async () => {
  const user = setupUser();
  const digest = "d".repeat(64);
  const client = createTestQueryClient({ keepCache: true });
  client.setQueryData(["pbs-servers", "pbs-1", "verify-jobs", ID, "config"], {
    config,
    digest: "a".repeat(64),
  });
  vi.mocked(apiClient.get).mockImplementation((path: string) =>
    Promise.resolve(
      path.endsWith(`/verify-jobs/${ID}`)
        ? { config, digest }
        : path.endsWith("/node-status")
          ? { version: "4.2", release: "14", repoid: "0123abcd", status: null }
          : {},
    ),
  );
  vi.mocked(apiClient.list).mockResolvedValue([]);
  vi.mocked(apiClient.put).mockResolvedValue({ status: "updated" });
  renderWithProviders(
    <VerifyJobTable jobs={[job]} pbsId="pbs-1" canRun canManage canDelete />,
    { client },
  );

  await user.click(
    screen.getByRole("button", { name: `Edit verify job ${ID}` }),
  );
  const comment = await screen.findByRole("textbox", { name: "Comment" });
  await user.clear(comment);
  await user.type(comment, "new");
  await user.click(screen.getByRole("button", { name: "Save" }));

  expect(apiClient.put).toHaveBeenCalledWith(
    `/api/v1/pbs-servers/pbs-1/verify-jobs/${ID}`,
    { comment: "new", digest },
  );
});
