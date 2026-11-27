import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import type { UserEvent } from "@testing-library/user-event";
import { apiClient } from "@/lib/api-client";
import { renderWithProviders } from "@/test/test-utils";
import { setupUser } from "@/test/user";
import { grantPermissions } from "@/test/permissions";
import { removedClusterEntry } from "@/test/audit-entry.fixtures";
import { stubObjectUrls } from "@/test/object-url";
import { useTaskLogStore } from "@/stores/task-log-store";
import { TaskLogPanel } from "@/components/layout/TaskLogPanel";
import { TaskProgressDialog } from "@/components/layout/TaskProgressDialog";
import { TasksPanel } from "@/features/tasks/components/TasksPanel";
import { DownloadTaskLogButton } from "./DownloadTaskLogButton";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

const UPID =
  "UPID:pve-01:0000A1B2:00000001:6A8CE407:qmshutdown:100:nexara@pve!tok01:";

beforeEach(() => {
  vi.clearAllMocks();
  grantPermissions("view:task");
  vi.mocked(apiClient.get).mockResolvedValue({
    status: "stopped",
    exit_status: "OK",
  });
  vi.mocked(apiClient.list).mockResolvedValue([{ n: 1, t: "TASK OK" }]);
});

afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe("DownloadTaskLogButton", () => {
  // Proxmox's task viewer offers the file once the task has stopped.
  it("is offered once the task has stopped, and saves that task's log", async () => {
    const { blobs } = stubObjectUrls();
    vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(
      () => undefined,
    );
    const user = setupUser();
    const view = renderWithProviders(
      <DownloadTaskLogButton clusterId="c1" upid={UPID} stopped={false} />,
    );
    expect(screen.queryByRole("button", { name: "Download" })).toBeNull();

    view.rerender(<DownloadTaskLogButton clusterId="c1" upid={UPID} stopped />);
    await user.click(screen.getByRole("button", { name: "Download" }));
    await waitFor(() => {
      expect(blobs).toHaveLength(1);
    });
    expect(await blobs[0]?.text()).toBe("TASK OK\n");
    expect(apiClient.list).toHaveBeenCalledWith(
      `/api/v1/clusters/c1/tasks/${encodeURIComponent(UPID)}/log`,
    );
  });
});

// Each view of a finished task carries the button.
it.each([
  [
    "the task's live view",
    () => {
      useTaskLogStore.setState({
        focusedTask: { clusterId: "c1", upid: UPID, description: "linux01" },
      });
      renderWithProviders(<TaskProgressDialog />);
      return Promise.resolve();
    },
  ],
  [
    "the Activity panel's expanded row",
    async (user: UserEvent) => {
      useTaskLogStore.setState({ panelOpen: true, focusedTask: null });
      vi.mocked(apiClient.list).mockResolvedValue([
        {
          ...removedClusterEntry,
          cluster_removed: false,
          task_status: "completed",
          details: JSON.stringify({ upid: UPID }),
        },
      ]);
      renderWithProviders(<TaskLogPanel />);
      await user.click(await screen.findByText(/linux01/));
    },
  ],
  [
    "the Tasks tab's expanded row",
    async (user: UserEvent) => {
      vi.mocked(apiClient.page).mockResolvedValue({
        items: [
          {
            id: "t1",
            cluster_id: "c1",
            upid: UPID,
            description: "shutdown linux01 (100)",
            status: "completed",
            exit_status: "OK",
            node: "pve-01",
            task_type: "qmshutdown",
            source: "nexara",
            progress: null,
            started_at: "2026-09-01T10:00:00Z",
            finished_at: "2026-09-01T10:00:09Z",
          },
        ],
        total: 1,
      });
      renderWithProviders(<TasksPanel />);
      await user.click(await screen.findByText("shutdown linux01 (100)"));
    },
  ],
])("%s offers Download", async (_where, open) => {
  await open(setupUser());
  expect(await screen.findByRole("button", { name: "Download" })).toBeVisible();
});
