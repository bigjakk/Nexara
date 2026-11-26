import { beforeEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor, within } from "@testing-library/react";
import type { UserEvent } from "@testing-library/user-event";
import { apiClient } from "@/lib/api-client";
import { renderWithProviders } from "@/test/test-utils";
import { setupUser } from "@/test/user";
import { grantPermissions } from "@/test/permissions";
import { removedClusterEntry } from "@/test/audit-entry.fixtures";
import { useTaskLogStore } from "@/stores/task-log-store";
import { TaskLogPanel } from "@/components/layout/TaskLogPanel";
import { TaskProgressDialog } from "@/components/layout/TaskProgressDialog";
import { TasksPanel } from "@/features/tasks/components/TasksPanel";
import { StopTaskButton } from "./StopTaskButton";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

const UPID =
  "UPID:pve-01:0000A1B2:00000001:6A8CE407:qmshutdown:100:nexara@pve!tok01:";

beforeEach(() => {
  vi.clearAllMocks();
  grantPermissions("manage:task", "view:task");
  vi.mocked(apiClient.get).mockResolvedValue({
    status: "running",
    exit_status: "",
  });
  vi.mocked(apiClient.list).mockResolvedValue([]);
  vi.mocked(apiClient.post).mockResolvedValue({
    upid: UPID,
    status: "stopped",
  });
});

describe("StopTaskButton", () => {
  it.each([
    ["a running task, to manage:task", true, "manage:task", true],
    ["a task that has ended", false, "manage:task", false],
    ["a running task, to view:task alone", true, "view:task", false],
  ])("is offered for %s", (_name, running, permission, shown) => {
    grantPermissions(permission);
    renderWithProviders(
      <StopTaskButton clusterId="c1" upid={UPID} running={running} />,
    );
    expect(screen.queryAllByRole("button", { name: "Stop" })).toHaveLength(
      shown ? 1 : 0,
    );
  });

  it("stops the task once confirmed", async () => {
    const user = setupUser();
    renderWithProviders(<StopTaskButton clusterId="c1" upid={UPID} running />);
    await user.click(screen.getByRole("button", { name: "Stop" }));
    const dialog = screen.getByRole("alertdialog", { name: "Stop this task?" });
    expect(apiClient.post).not.toHaveBeenCalled();

    await user.click(within(dialog).getByRole("button", { name: "Stop" }));
    await waitFor(() => {
      expect(apiClient.post).toHaveBeenCalledWith(
        `/api/v1/clusters/c1/tasks/${encodeURIComponent(UPID)}/stop`,
      );
    });
  });
});

// Each view of a running task carries the button.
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
          task_status: "running",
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
            status: "running",
            exit_status: "",
            node: "pve-01",
            task_type: "qmshutdown",
            source: "nexara",
            progress: null,
            started_at: "2026-09-01T10:00:00Z",
            finished_at: null,
          },
        ],
        total: 1,
      });
      renderWithProviders(<TasksPanel />);
      await user.click(await screen.findByText("shutdown linux01 (100)"));
    },
  ],
])("%s offers Stop", async (_where, open) => {
  await open(setupUser());
  expect(await screen.findByRole("button", { name: "Stop" })).toBeVisible();
});
