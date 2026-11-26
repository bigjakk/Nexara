import { beforeEach, expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";
import { renderWithProviders } from "@/test/test-utils";
import { setupUser } from "@/test/user";
import { apiClient } from "@/lib/api-client";
import { SyncJobDialog } from "./SyncJobDialog";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

const mockedGet = vi.mocked(apiClient.get);
const mockedList = vi.mocked(apiClient.list);
const mockedPut = vi.mocked(apiClient.put);

beforeEach(() => {
  vi.clearAllMocks();
});

// An edit starts from a read of its own and sends only what moved, with that
// read's digest, so PBS refuses it if the job changed since.
it("sends only a changed comment, with the digest of the read it opened with", async () => {
  const user = setupUser();
  const digest = "d".repeat(64);
  mockedGet.mockImplementation((path: string) =>
    Promise.resolve(
      path.includes("/sync-jobs/")
        ? {
            config: {
              id: "s-0000000a-0001",
              store: "datastore01",
              remote: "remote01",
              "remote-store": "datastore02",
              schedule: "hourly",
              comment: "copy",
            },
            digest,
          }
        : { version: "4.2", release: "14" },
    ),
  );
  mockedList.mockResolvedValue([]);
  mockedPut.mockResolvedValue({ status: "updated" });
  const onClose = vi.fn();
  renderWithProviders(
    <SyncJobDialog
      pbsId="pbs-1"
      target={{ jobId: "s-0000000a-0001", direction: "pull" }}
      onClose={onClose}
    />,
  );

  const box = await screen.findByRole("textbox", { name: "Comment" });
  await user.clear(box);
  await user.type(box, "copy again");
  await user.click(screen.getByRole("button", { name: "Save" }));

  expect(mockedPut).toHaveBeenCalledWith(
    "/api/v1/pbs-servers/pbs-1/sync-jobs/s-0000000a-0001",
    { comment: "copy again", digest },
  );
  await vi.waitFor(() => {
    expect(onClose).toHaveBeenCalled();
  });
});
