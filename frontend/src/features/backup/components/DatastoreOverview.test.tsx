import { expect, it, vi } from "vitest";
import { screen, waitFor, within } from "@testing-library/react";
import { renderWithProviders } from "@/test/test-utils";
import { setupUser } from "@/test/user";
import { apiClient } from "@/lib/api-client";
import { DatastoreOverview } from "./DatastoreOverview";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

// A read that failed is not an answer of "none": the strip shows a dash for
// what it could not find out, and each chart says it could not be loaded.
it("does not report nothing for what could not be read", async () => {
  const user = setupUser();
  vi.mocked(apiClient.list).mockRejectedValue(new Error("unreachable"));
  vi.mocked(apiClient.get).mockRejectedValue(new Error("unreachable"));
  renderWithProviders(
    <DatastoreOverview
      pbsId="p1"
      datastores={[{ store: "datastore01", total: 100, used: 10, avail: 90 }]}
      canManage={false}
    />,
  );

  expect(
    await screen.findByText("Usage could not be loaded."),
  ).toBeInTheDocument();
  expect(screen.queryByText("None")).toBeNull();
  expect(screen.queryByText("No verify job")).toBeNull();

  await user.click(screen.getByRole("button", { name: "Forecast" }));
  expect(
    screen.getByText(/could not be loaded, so there is nothing to project/),
  ).toBeInTheDocument();

  await user.click(screen.getByRole("button", { name: "I/O" }));
  expect(
    await screen.findByText("I/O could not be loaded from the server."),
  ).toBeInTheDocument();
});

// A datastore PBS cannot size has no figures: a dash and PBS's reason, never 0 B.
it("shows a dash and the reason for a datastore PBS cannot size", async () => {
  vi.mocked(apiClient.list).mockResolvedValue([]);
  vi.mocked(apiClient.get).mockResolvedValue({});
  renderWithProviders(
    <DatastoreOverview
      pbsId="p1"
      datastores={[
        {
          store: "datastore02",
          total: null,
          used: null,
          avail: null,
          "mount-status": "notmounted",
        },
      ]}
      canManage={false}
    />,
  );

  expect(await screen.findByText("Not mounted")).toBeInTheDocument();
  expect(screen.queryByText("0 B")).toBeNull();
});

// The Garbage collection stat says how the last run went from PBS's GC
// status, which keeps it however many tasks have run since; the server's
// recent task list does not.
it("reads the last garbage collection from the GC status", async () => {
  vi.mocked(apiClient.list).mockResolvedValue([]);
  vi.mocked(apiClient.get).mockImplementation((path: string) =>
    Promise.resolve(
      path.endsWith("/gc")
        ? {
            store: "datastore01",
            upid: "UPID:pbs01:0000ABCD:00012345:00000000:66F00000:garbage_collection:datastore01:root@pam:",
            schedule: "daily",
            "last-run-state": "OK",
            "last-run-endtime": Math.floor(Date.now() / 1000) - 3 * 3600,
          }
        : {},
    ),
  );
  renderWithProviders(
    <DatastoreOverview
      pbsId="p1"
      datastores={[{ store: "datastore01", total: 100, used: 10, avail: 90 }]}
      canManage={false}
    />,
  );

  expect(await screen.findByText(/^Last run OK/)).toBeInTheDocument();
  expect(screen.getByRole("button", { name: "GC log" })).toBeInTheDocument();
});

// Free says PBS's own estimate (0: its flat trend), and the chunks the last GC
// left marked bad are counted, as PBS's datastore summary shows both.
it("shows PBS's estimate under Free and the bad chunks the last GC left", async () => {
  vi.mocked(apiClient.list).mockResolvedValue([]);
  vi.mocked(apiClient.get).mockResolvedValue({});
  const gc = {
    upid: null,
    "index-file-count": 2,
    "index-data-bytes": 4096,
    "disk-bytes": 1024,
    "disk-chunks": 3,
    "removed-bytes": 0,
    "removed-chunks": 0,
    "pending-bytes": 0,
    "pending-chunks": 0,
    "removed-bad": 0,
    "still-bad": 2,
  };
  renderWithProviders(
    <DatastoreOverview
      pbsId="p1"
      datastores={[
        {
          store: "datastore01",
          total: 100,
          used: 10,
          avail: 90,
          "estimated-full-date": 0,
          "gc-status": gc,
        },
      ]}
      canManage={false}
    />,
  );

  expect(await screen.findByText("Estimated full: Never")).toBeInTheDocument();
  expect(screen.getByText("Bad chunks").nextElementSibling).toHaveTextContent(
    "2",
  );
});

// The I/O windows are PBS's own, a year included (RRDTypeSelector.js).
it("reads a year of I/O from PBS's RRD", async () => {
  const user = setupUser();
  vi.mocked(apiClient.list).mockResolvedValue([]);
  vi.mocked(apiClient.get).mockResolvedValue({});
  renderWithProviders(
    <DatastoreOverview
      pbsId="p1"
      datastores={[{ store: "datastore01", total: 100, used: 10, avail: 90 }]}
      canManage={false}
    />,
  );

  await user.click(screen.getByRole("button", { name: "I/O" }));
  await user.click(screen.getByRole("button", { name: "1y" }));
  await waitFor(() => {
    expect(apiClient.list).toHaveBeenCalledWith(
      "/api/v1/pbs-servers/p1/datastores/datastore01/rrd?timeframe=year&cf=AVERAGE",
    );
  });
});

// A removable datastore offers Mount while its device is out and Unmount while
// it is in; Unmount asks first, and each opens the task PBS started.
it("offers a removable datastore Mount and Unmount, and Unmount asks first", async () => {
  const user = setupUser();
  vi.mocked(apiClient.list).mockResolvedValue([]);
  vi.mocked(apiClient.get).mockResolvedValue({
    "backing-device": "00000000-0000-4000-8000-000000000001",
  });
  vi.mocked(apiClient.post).mockResolvedValue({
    upid: "UPID:pbs-01:0000ABCD:00012345:00000000:66F00000:mount-device:datastore01:root@pam:",
  });
  const store = { store: "datastore01", total: null, used: null, avail: null };
  const first = renderWithProviders(
    <DatastoreOverview
      pbsId="p1"
      datastores={[{ ...store, "mount-status": "notmounted" }]}
      canManage
    />,
  );

  await user.click(await screen.findByRole("button", { name: "Mount" }));
  await waitFor(() => {
    expect(apiClient.post).toHaveBeenCalledWith(
      "/api/v1/pbs-servers/p1/datastores/datastore01/mount",
    );
  });
  expect(screen.queryByRole("button", { name: "Unmount" })).toBeNull();

  vi.mocked(apiClient.post).mockClear();
  // The mount's task window is modal: start over for the mounted store.
  first.unmount();
  renderWithProviders(
    <DatastoreOverview
      pbsId="p1"
      datastores={[{ ...store, "mount-status": "mounted" }]}
      canManage
    />,
  );
  await user.click(await screen.findByRole("button", { name: "Unmount" }));
  expect(apiClient.post).not.toHaveBeenCalled();
  await user.click(
    within(await screen.findByRole("alertdialog")).getByRole("button", {
      name: "Unmount",
    }),
  );
  await waitFor(() => {
    expect(apiClient.post).toHaveBeenCalledWith(
      "/api/v1/pbs-servers/p1/datastores/datastore01/unmount",
    );
  });
});

// Backup groups is PBS's total of groups holding snapshots, by type in PBS's
// order; a type PBS left out is not listed.
it("counts the backup groups per type from the verbose status", async () => {
  vi.mocked(apiClient.list).mockResolvedValue([]);
  vi.mocked(apiClient.get).mockImplementation((path: string) =>
    Promise.resolve(
      path.includes("/status")
        ? {
            total: 100,
            used: 10,
            avail: 90,
            counts: {
              vm: { groups: 3, snapshots: 9 },
              ct: { groups: 1, snapshots: 2 },
            },
          }
        : {},
    ),
  );
  renderWithProviders(
    <DatastoreOverview
      pbsId="p1"
      datastores={[{ store: "datastore01", total: 100, used: 10, avail: 90 }]}
      canManage={false}
    />,
  );

  expect(await screen.findByText("VM 3 · CT 1")).toBeInTheDocument();
  expect(
    screen.getByText("Backup groups").nextElementSibling,
  ).toHaveTextContent("4");
});

// The 30d (PBS) window is PBS's own history; with none it says so in words.
it("offers PBS's own month of usage as a window", async () => {
  const user = setupUser();
  vi.mocked(apiClient.list).mockResolvedValue([]);
  vi.mocked(apiClient.get).mockResolvedValue({});
  renderWithProviders(
    <DatastoreOverview
      pbsId="p1"
      datastores={[{ store: "datastore01", total: 100, used: 10, avail: 90 }]}
      canManage={false}
    />,
  );

  await user.click(await screen.findByRole("button", { name: "30d (PBS)" }));
  expect(
    screen.getByText("PBS has no usage history for this datastore."),
  ).toBeInTheDocument();
});
