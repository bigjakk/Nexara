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
      canDelete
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

// PBS refuses Unmount when done without Run on mount, so the box follows it.
it("offers Unmount when done only with Run on mount", async () => {
  const user = setupUser();
  mockedGet.mockResolvedValue({ version: "4.2", release: "14" });
  mockedList.mockImplementation((path: string) =>
    Promise.resolve(
      path === "/api/v1/pbs-servers"
        ? [{ id: "pbs-1", name: "pbs01", token_id: "nexara@pbs!token01" }]
        : [],
    ),
  );
  renderWithProviders(
    <SyncJobDialog
      pbsId="pbs-1"
      target={{ direction: "pull" }}
      canDelete
      onClose={vi.fn()}
    />,
  );

  await user.click(await screen.findByRole("checkbox", { name: "Advanced" }));
  const unmount = screen.getByRole("checkbox", { name: "Unmount when done" });
  expect(unmount).toBeDisabled();
  await user.click(screen.getByRole("checkbox", { name: "Run on mount" }));
  expect(unmount).toBeEnabled();
});

/** A new pull job's dialog, for a caller with delete:backup or without. */
function openNewJob(canDelete: boolean) {
  mockedGet.mockResolvedValue({ version: "4.2", release: "14" });
  mockedList.mockResolvedValue([]);
  renderWithProviders(
    <SyncJobDialog
      pbsId="pbs-1"
      target={{ direction: "pull" }}
      canDelete={canDelete}
      onClose={vi.fn()}
    />,
  );
}

// A value PBS would refuse shuts Save, and the field says why.
it("says why a group worker count shuts Save", async () => {
  const user = setupUser();
  openNewJob(true);
  await user.click(await screen.findByRole("checkbox", { name: "Advanced" }));
  await user.type(screen.getByLabelText("Group workers"), "33");
  expect(screen.getByText("A whole number from 1 to 32.")).toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
});

// Remove vanished makes the job's runs delete backups: without delete:backup
// it cannot be turned on, and says why.
it("offers Remove vanished only with delete:backup", async () => {
  openNewJob(false);
  expect(
    await screen.findByRole("checkbox", { name: "Remove vanished" }),
  ).toBeDisabled();
  expect(
    screen.getByText(
      "Removing what the source no longer has needs the delete:backup permission.",
    ),
  ).toBeInTheDocument();
});

// PBS's group selector takes a group it does not list; so does a filter row.
it("sends a group the source does not list, typed in", async () => {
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
              "group-filter": ["group:vm/101"],
            },
            digest,
          }
        : { version: "4.2", release: "14" },
    ),
  );
  mockedList.mockImplementation((path: string) =>
    Promise.resolve(
      path.endsWith("/groups")
        ? [
            {
              "backup-type": "vm",
              "backup-id": "101",
              "last-backup": 0,
              "backup-count": 1,
            },
          ]
        : [],
    ),
  );
  mockedPut.mockResolvedValue({ status: "updated" });
  renderWithProviders(
    <SyncJobDialog
      pbsId="pbs-1"
      target={{ jobId: "s-0000000a-0001", direction: "pull" }}
      canDelete
      onClose={vi.fn()}
    />,
  );

  await user.click(await screen.findByRole("tab", { name: "Group filter" }));
  const value = screen.getByRole("combobox", { name: "Filter value" });
  await user.clear(value);
  await user.type(value, "vm/999");
  await user.click(screen.getByRole("button", { name: "Save" }));

  expect(mockedPut).toHaveBeenCalledWith(expect.anything(), {
    "group-filter": ["group:vm/999"],
    digest,
  });
});

// Local pulls need PBS 3.0.5 and transfer-last 2.4.2; a push job whose list
// row has no configuration yet still gets the push description.
it.each([
  ["2.4.1", false, false],
  ["3.0.4", false, true],
  ["4.2.14", true, true],
])(
  "on PBS %s offers Location: %s, Transfer last: %s",
  async (version, location, transferLast) => {
    const user = setupUser();
    const [major = "", minor = "", release = ""] = version.split(".");
    mockedGet.mockResolvedValue({ version: `${major}.${minor}`, release });
    mockedList.mockResolvedValue([]);
    renderWithProviders(
      <SyncJobDialog
        pbsId="pbs-1"
        target={{ direction: "pull" }}
        canDelete
        onClose={vi.fn()}
      />,
    );
    await user.click(await screen.findByRole("checkbox", { name: "Advanced" }));
    await vi.waitFor(() => {
      expect(screen.queryByLabelText("Location") !== null).toBe(location);
      expect(screen.queryByLabelText("Transfer last") !== null).toBe(
        transferLast,
      );
    });
  },
);

it("describes an edited push job as a push", async () => {
  mockedGet.mockImplementation((path: string) =>
    Promise.resolve(
      path.includes("/sync-jobs/")
        ? {
            config: {
              id: "s-0000000a-0001",
              store: "datastore01",
              remote: "remote01",
              "remote-store": "datastore02",
              "sync-direction": "push",
            },
            digest: "d".repeat(64),
          }
        : { version: "4.2", release: "14" },
    ),
  );
  mockedList.mockResolvedValue([]);
  renderWithProviders(
    <SyncJobDialog
      pbsId="pbs-1"
      target={{ jobId: "s-0000000a-0001", direction: "pull" }}
      canDelete
      onClose={vi.fn()}
    />,
  );
  expect(
    await screen.findByText(/Copies backups from one of this server's/),
  ).toBeInTheDocument();
});

// Typed before the version is read, then PBS answers it is too old for it.
it("drops a Transfer last typed before an old version was read", async () => {
  const user = setupUser();
  const digest = "d".repeat(64);
  let version: (v: unknown) => void = () => undefined;
  const versionRead = new Promise((resolve) => {
    version = resolve;
  });
  mockedGet.mockImplementation((path: string) =>
    path.includes("/sync-jobs/")
      ? Promise.resolve({
          config: {
            id: "s-0000000a-0001",
            store: "datastore01",
            remote: "remote01",
            "remote-store": "datastore02",
            comment: "copy",
          },
          digest,
        })
      : versionRead,
  );
  mockedList.mockResolvedValue([]);
  mockedPut.mockResolvedValue({ status: "updated" });
  renderWithProviders(
    <SyncJobDialog
      pbsId="pbs-1"
      target={{ jobId: "s-0000000a-0001", direction: "pull" }}
      canDelete
      onClose={vi.fn()}
    />,
  );

  await user.click(await screen.findByRole("checkbox", { name: "Advanced" }));
  await user.type(screen.getByLabelText("Transfer last"), "5");
  version({ version: "2.4", release: "1" });
  await vi.waitFor(() => {
    expect(screen.queryByLabelText("Transfer last")).not.toBeInTheDocument();
  });
  const box = screen.getByRole("textbox", { name: "Comment" });
  await user.clear(box);
  await user.type(box, "copy again");
  await user.click(screen.getByRole("button", { name: "Save" }));

  expect(mockedPut).toHaveBeenCalledWith(expect.anything(), {
    comment: "copy again",
    digest,
  });
});
