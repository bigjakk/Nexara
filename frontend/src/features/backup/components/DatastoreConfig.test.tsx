import { describe, it, expect, vi, beforeEach } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import { renderWithProviders } from "@/test/test-utils";
import { setupUser } from "@/test/user";
import { ApiClientError, apiClient } from "@/lib/api-client";
import { DatastoreComment } from "./DatastoreComment";
import { DatastoreConfig } from "./DatastoreConfig";
import type { PBSPruneJob } from "../types/backup";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

const mockedGet = vi.mocked(apiClient.get);
const mockedList = vi.mocked(apiClient.list);
const mockedPut = vi.mocked(apiClient.put);

const STORE = "datastore01";

/** The datastore's own config, as PBS >= 2.2 reports it: no prune keys at all. */
const configWithoutPrune = {
  name: STORE,
  path: "/mnt/backup",
  "gc-schedule": "daily",
};

function job(over: Partial<PBSPruneJob> = {}): PBSPruneJob {
  return { id: "j1", store: STORE, schedule: "daily", ...over };
}

beforeEach(() => {
  vi.clearAllMocks();
});

describe("DatastoreConfig", () => {
  it("renders the prune job's schedule, retention and runs", async () => {
    mockedGet.mockResolvedValue(configWithoutPrune);
    mockedList.mockResolvedValue([
      job({
        "keep-daily": 14,
        "last-run-endtime": 1787683680,
        "last-run-state": "OK",
        "next-run": 1787727600,
      }),
    ]);

    renderWithProviders(
      <DatastoreConfig pbsId="pbs-1" store={STORE} canManage={false} />,
    );

    expect(await screen.findByText(/daily \(prune job\)/i)).toBeInTheDocument();
    expect(screen.getByText("daily 14")).toBeInTheDocument();
    expect(screen.getByText("Last prune")).toBeInTheDocument();
    expect(screen.getByText("Next prune")).toBeInTheDocument();
    expect(screen.queryByText(/not set/i)).not.toBeInTheDocument();
  });

  it("ignores jobs belonging to another datastore", async () => {
    mockedGet.mockResolvedValue(configWithoutPrune);
    mockedList.mockResolvedValue([job({ store: "Other-Datastore" })]);

    renderWithProviders(
      <DatastoreConfig pbsId="pbs-1" store={STORE} canManage={false} />,
    );
    expect(await screen.findByText(/not configured/i)).toBeInTheDocument();
  });
});

// PBS 4.2.15 holds Markdown notes: they render, the editor keeps every line and
// Save sends them with the read's digest. Before it the editor is one line,
// unless a stored comment already has a line break (an input would strip it).
const NOTE = "# Title\n- a";
it.each([
  { version: "4.2.15", stored: NOTE, tag: "TEXTAREA" },
  { version: "4.2.15", stored: "one", tag: "TEXTAREA" },
  { version: "4.1.6", stored: "one", tag: "INPUT" },
  { version: "4.1.6", stored: NOTE, tag: "TEXTAREA" },
])(
  "edits $stored on PBS $version in a $tag",
  async ({ version, stored, tag }) => {
    const user = setupUser();
    const digest = "d".repeat(64);
    mockedGet.mockImplementation((path: string) =>
      Promise.resolve(
        path.endsWith("/config")
          ? { ...configWithoutPrune, comment: stored, digest }
          : path.endsWith("/node-status")
            ? { version: version.slice(0, 3), release: version.slice(4) }
            : {},
      ),
    );
    mockedPut.mockResolvedValue({ status: "updated" });
    renderWithProviders(
      <DatastoreComment pbsId="pbs-1" store={STORE} canManage />,
    );

    if (stored === NOTE && version === "4.2.15") {
      expect(
        await screen.findByRole(
          "heading",
          { name: "Title" },
          { timeout: 10_000 },
        ),
      ).toBeInTheDocument();
      expect(screen.getByRole("listitem")).toHaveTextContent("a");
    }
    await user.click(
      await screen.findByRole(
        "button",
        { name: "Edit the comment" },
        { timeout: 10_000 },
      ),
    );
    const box = await screen.findByRole(
      "textbox",
      { name: "Comment" },
      { timeout: 10_000 },
    );
    expect(box.tagName).toBe(tag);
    expect(box).toHaveValue(stored);
    if (stored === NOTE && version === "4.2.15") {
      await user.type(box, "b");
      await user.click(screen.getByRole("button", { name: "Save" }));
      expect(mockedPut).toHaveBeenCalledWith(expect.anything(), {
        comment: `${NOTE}b`,
        digest,
      });
    }
  },
);

// An editor starts from a read of its own, not the card's minutes-old copy,
// and sends only what changed with THAT read's digest; a stale digest (409)
// offers Reload, which starts the form over from a new read and its digest.
it("sends only the change and the digest of the read the editor opened with", async () => {
  const user = setupUser();
  const digests = ["a", "b", "c"].map((d) => d.repeat(64));
  let reads = 0;
  mockedGet.mockImplementation((path: string) =>
    Promise.resolve(
      path.endsWith("/config")
        ? {
            ...configWithoutPrune,
            comment: "old",
            digest: digests[Math.min(reads++, 2)],
          }
        : {},
    ),
  );
  mockedList.mockResolvedValue([]);
  mockedPut
    .mockRejectedValueOnce(
      new ApiClientError(409, { error: "conflict", message: "changed" }),
    )
    .mockResolvedValueOnce({ status: "updated" });
  renderWithProviders(
    <DatastoreComment pbsId="pbs-1" store={STORE} canManage />,
  );

  const rewrite = async () => {
    const box = await screen.findByRole("textbox", { name: "Comment" });
    await user.clear(box);
    await user.type(box, "new");
    await user.click(screen.getByRole("button", { name: "Save" }));
  };
  await user.click(
    await screen.findByRole("button", { name: "Edit the comment" }),
  );
  await rewrite();
  expect(mockedPut).toHaveBeenLastCalledWith(expect.anything(), {
    comment: "new",
    digest: digests[1],
  });

  await user.click(await screen.findByRole("button", { name: "Reload" }));
  expect(await screen.findByRole("textbox", { name: "Comment" })).toHaveValue(
    "old",
  );
  await rewrite();
  expect(mockedPut).toHaveBeenLastCalledWith(expect.anything(), {
    comment: "new",
    digest: digests[2],
  });
  await vi.waitFor(() => {
    expect(screen.queryByRole("dialog")).toBeNull();
  });
});

// Read only and Offline make backups to the datastore fail, so Save asks
// first, in those words, and only Confirm sends the mode PBS's editor writes.
it("confirms putting a datastore offline before it sends the mode", async () => {
  const user = setupUser();
  const digest = "d".repeat(64);
  mockedGet.mockImplementation((path: string) =>
    Promise.resolve(
      path.endsWith("/config") ? { ...configWithoutPrune, digest } : {},
    ),
  );
  mockedList.mockResolvedValue([]);
  mockedPut.mockResolvedValue({ status: "updated" });
  renderWithProviders(
    <DatastoreConfig pbsId="pbs-1" store={STORE} canManage />,
  );

  await user.click(
    await screen.findByRole("button", { name: "Edit the maintenance mode" }),
  );
  await user.click(
    await screen.findByRole("combobox", { name: "Maintenance type" }),
  );
  await user.click(await screen.findByRole("option", { name: "Offline" }));
  await user.click(screen.getByRole("button", { name: "Save" }));

  expect(
    screen.getByText("Backups to this datastore fail while it is offline."),
  ).toBeInTheDocument();
  expect(mockedPut).not.toHaveBeenCalled();
  await user.click(screen.getByRole("button", { name: "Confirm" }));
  expect(mockedPut).toHaveBeenCalledWith(expect.anything(), {
    "maintenance-mode": "type=offline",
    digest,
  });
});

// An S3 datastore's thresholds row edits the property string in place and
// keeps the keys it did not touch (PBS 4.1.7).
it("edits an S3 datastore's notification thresholds", async () => {
  const user = setupUser();
  mockedGet.mockImplementation((path: string) =>
    Promise.resolve(
      path.endsWith("/config")
        ? {
            ...configWithoutPrune,
            backend: "type=s3,client=endpoint01,bucket=bucket01",
            "notification-thresholds": "s3-get=1000",
            digest: "d".repeat(64),
          }
        : { version: "4.2", release: "14" },
    ),
  );
  mockedList.mockResolvedValue([]);
  mockedPut.mockResolvedValue({});
  renderWithProviders(
    <DatastoreConfig pbsId="pbs-1" store={STORE} canManage />,
  );

  await user.click(
    await screen.findByRole("button", {
      name: "Edit the notification thresholds",
    }),
  );
  await user.type(await screen.findByLabelText("Upload"), "10GiB");
  await user.click(screen.getByRole("button", { name: "Save" }));

  await waitFor(() => {
    expect(mockedPut).toHaveBeenCalledWith(
      "/api/v1/pbs-servers/pbs-1/datastores/datastore01/config",
      {
        "notification-thresholds": "s3-get=1000,s3-upload=10GiB",
        digest: "d".repeat(64),
      },
    );
  });
});

// A mode that is set shows the tasks it still waits on; none, nothing.
it("counts the conflicting tasks of a maintenance mode", async () => {
  mockedGet.mockImplementation((path: string) =>
    Promise.resolve(
      path.endsWith("/active-operations")
        ? { read: 1, write: 2 }
        : { ...configWithoutPrune, "maintenance-mode": "type=offline" },
    ),
  );
  mockedList.mockResolvedValue([]);
  renderWithProviders(
    <DatastoreConfig pbsId="pbs-1" store={STORE} canManage />,
  );

  expect(
    await screen.findByText("3 conflicting tasks still active."),
  ).toBeInTheDocument();
});
