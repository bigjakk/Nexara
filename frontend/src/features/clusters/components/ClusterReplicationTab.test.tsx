import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { ClusterReplicationTab } from "./ClusterReplicationTab";
import { createTestQueryClient, renderWithProviders } from "@/test/test-utils";
import type { ReplicationJob } from "@/features/replication/api/replication-queries";

vi.mock("@/hooks/useAuth", () => ({
  useAuth: () => ({ canManage: () => true }),
}));

const CLUSTER = "cccccccc-0000-0000-0000-000000000003";
const JOBS_PATH = `/api/v1/clusters/${CLUSTER}/replication`;

const JOBS: ReplicationJob[] = [
  {
    id: "101-0",
    type: "local",
    source: "pve-01",
    target: "pve-02",
    guest: 101,
  },
  {
    id: "102-0",
    type: "local",
    source: "pve-01",
    target: "pve-03",
    guest: 102,
  },
];

/** The jobs the stubbed list returns. */
let served: ReplicationJob[] = JOBS;

/** Every request other than a GET, as "METHOD path". */
let writes: string[] = [];

function json(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

beforeEach(() => {
  writes = [];
  served = JOBS;
  vi.stubGlobal(
    "fetch",
    vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
      const url =
        typeof input === "string"
          ? input
          : input instanceof URL
            ? input.href
            : input.url;
      if (url === "/api/v1/auth/refresh") {
        return Promise.resolve(new Response("{}", { status: 401 }));
      }
      const method = init?.method ?? "GET";
      if (method !== "GET") {
        writes.push(`${method} ${url}`);
        return Promise.resolve(json(200, { status: "ok" }));
      }
      const items = url === JOBS_PATH ? served : [];
      return Promise.resolve(json(200, { items, total: items.length }));
    }),
  );
});

afterEach(() => {
  vi.unstubAllGlobals();
});

async function openDialog() {
  renderWithProviders(<ClusterReplicationTab clusterId={CLUSTER} />, {
    client: createTestQueryClient({ keepCache: true }),
    router: false,
  });
  const user = userEvent.setup();
  // The second row, so a delete aimed at the first row would show.
  await user.click(
    await screen.findByRole("button", {
      name: "Delete replication job 102-0",
    }),
  );
  const dialog = await screen.findByRole("alertdialog");
  return { user, dialog };
}

describe("ClusterReplicationTab — deleting a job", () => {
  it("asks first, naming the job and what it deletes on the target, and sends nothing yet", async () => {
    const { dialog } = await openDialog();

    expect(
      within(dialog).getByRole("heading", {
        name: "Delete replication job 102-0?",
      }),
    ).toBeInTheDocument();
    // Without keep, Proxmox deletes the replicated volumes on the target.
    expect(dialog).toHaveTextContent(
      "Proxmox deletes the copy of guest 102's disks on pve-03, which cannot be recovered",
    );
    expect(writes).toEqual([]);
  });

  it("sends nothing on Cancel", async () => {
    const { user, dialog } = await openDialog();

    await user.click(within(dialog).getByRole("button", { name: "Cancel" }));
    await waitFor(() => {
      expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
    });
    expect(writes).toEqual([]);
  });

  it("deletes exactly the job it was opened for, once, on Delete", async () => {
    const { user, dialog } = await openDialog();

    await user.click(within(dialog).getByRole("button", { name: "Delete" }));
    await waitFor(() => {
      expect(writes).toEqual([`DELETE ${JOBS_PATH}/102-0`]);
    });
    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
  });
});

describe("ClusterReplicationTab — status badge", () => {
  // Proxmox reports run state per node; an unread job must not read "OK".
  it.each([
    [{ fail_count: 3, error: "boom", status_known: true }, "Error (3)"],
    [{ status_known: false }, "Unknown"],
    [{ remove_job: "local", status_known: true }, "Removal scheduled"],
    [
      { disable: 1, fail_count: 3, error: "boom", status_known: true },
      "Disabled",
    ],
  ])("shows %j as %s", async (state, badge) => {
    served = [
      { id: "101-0", type: "local", target: "pve-02", guest: 101, ...state },
    ];
    renderWithProviders(<ClusterReplicationTab clusterId={CLUSTER} />, {
      client: createTestQueryClient({ keepCache: true }),
      router: false,
    });
    expect(await screen.findByText(badge)).toBeInTheDocument();
  });
});
