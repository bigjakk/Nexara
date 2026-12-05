import { beforeEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor, within } from "@testing-library/react";
import { apiClient } from "@/lib/api-client";
import { renderWithProviders } from "@/test/test-utils";
import { grantPermissions } from "@/test/permissions";
import { setupUser } from "@/test/user";
import { DatastoreOverview } from "./DatastoreOverview";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);
vi.mock("sonner", async () => (await import("@/test/mocks")).sonnerMock());

const UPID =
  "UPID:pbs-01:0000ABCD:00012345:00000000:66F00000:s3-refresh:datastore01:root@pam:";

beforeEach(() => {
  vi.clearAllMocks();
  grantPermissions(
    "view:pbs",
    "view:backup",
    "manage:backup",
    "manage:pbs",
    "delete:pbs",
  );
  vi.mocked(apiClient.list).mockResolvedValue([]);
  vi.mocked(apiClient.get).mockImplementation((path: unknown) => {
    const p = String(path);
    if (p.endsWith("/datastore02/config")) return Promise.resolve({});
    if (p.endsWith("/config")) {
      return Promise.resolve({
        backend: "type=s3,client=endpoint01,bucket=bucket01",
      });
    }
    if (p.endsWith("/s3-statistics")) {
      return Promise.resolve({
        "backend-type": "s3",
        "s3-statistics": {
          downloaded: 2048,
          uploaded: 1024,
          get: 5,
          post: 0,
          put: 3,
          head: 1,
          delete: 2,
        },
      });
    }
    return Promise.resolve({ version: "4.2", release: "14" });
  });
  vi.mocked(apiClient.post).mockResolvedValue({ upid: UPID });
  vi.mocked(apiClient.delete).mockResolvedValue({ upid: UPID });
});

const S3_STORE = {
  store: "datastore01",
  total: 100,
  used: 10,
  avail: 90,
  "backend-type": "s3",
};
const LOCAL_STORE = {
  ...S3_STORE,
  store: "datastore02",
  "backend-type": "filesystem",
};

describe("an S3 datastore on the Backup page", () => {
  // Only an S3 store has the refresh, the cache usage label and the S3 cells.
  it("shows the refresh, its endpoint and its counters, and a local one does not", async () => {
    const user = setupUser();
    renderWithProviders(
      <DatastoreOverview
        pbsId="p1"
        datastores={[S3_STORE, LOCAL_STORE]}
        canManage
      />,
    );

    const s3Panel = await screen.findByRole("region", { name: "datastore01" });
    const localPanel = screen.getByRole("region", { name: "datastore02" });
    expect(within(s3Panel).getByText("Local Cache Usage")).toBeInTheDocument();
    expect(await within(s3Panel).findByText("endpoint01")).toBeInTheDocument();
    expect(await within(s3Panel).findByText("↓ 2.0 KiB")).toBeInTheDocument();
    expect(
      within(localPanel).queryByRole("button", {
        name: "Refresh contents from S3 bucket",
      }),
    ).toBeNull();
    expect(within(localPanel).queryByText("Local Cache Usage")).toBeNull();

    await user.click(
      within(s3Panel).getByRole("button", {
        name: "Refresh contents from S3 bucket",
      }),
    );
    await user.click(await screen.findByRole("button", { name: "Refresh" }));
    await waitFor(() => {
      expect(apiClient.post).toHaveBeenCalledWith(
        "/api/v1/pbs-servers/p1/datastores/datastore01/s3-refresh",
      );
    });
  });
});

// PBS names the backend in the usage list only from 4.1.6, so an S3 datastore on an
// older server is known by its configuration, as PBS's own interface does.
it("knows an S3 datastore by its configuration when the usage list does not say", async () => {
  renderWithProviders(
    <DatastoreOverview
      pbsId="p1"
      datastores={[{ store: "datastore01", total: 100, used: 10, avail: 90 }]}
      canManage
    />,
  );
  expect(await screen.findByText("Local Cache Usage")).toBeInTheDocument();
  expect(
    screen.getByRole("button", { name: "Refresh contents from S3 bucket" }),
  ).toBeInTheDocument();
});

// The window of a removal's task belongs to the page: the datastore's panel goes
// from the list as soon as PBS drops it, and must not take the window with it.
it("keeps the removal's task window when the datastore leaves the list", async () => {
  const user = setupUser();
  const props = { pbsId: "p1", canManage: true } as const;
  const { rerender } = renderWithProviders(
    <DatastoreOverview {...props} datastores={[S3_STORE]} />,
  );
  await user.click(await screen.findByRole("button", { name: "Remove" }));
  const dialog = await screen.findByRole("alertdialog");
  await user.type(within(dialog).getByRole("textbox"), "datastore01");
  await user.click(within(dialog).getByRole("button", { name: "Remove" }));
  expect(
    await screen.findByText("Remove datastore datastore01"),
  ).toBeInTheDocument();

  rerender(<DatastoreOverview {...props} datastores={[]} />);
  expect(screen.getByText("Remove datastore datastore01")).toBeInTheDocument();
});
