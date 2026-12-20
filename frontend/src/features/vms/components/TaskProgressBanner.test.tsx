import type { ReactElement } from "react";
import { act, screen } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { TaskProgressDialog } from "@/components/layout/TaskProgressDialog";
import { ApiClientError, apiClient } from "@/lib/api-client";
import { useTaskLogStore } from "@/stores/task-log-store";
import { renderWithProviders } from "@/test/test-utils";
import { TaskProgressBanner } from "./TaskProgressBanner";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

const UPID =
  "UPID:pve-01:0000A1B2:0000C3D4:6540A1B2:srvreload:pveproxy:root@pam:";

afterEach(() => {
  vi.useRealTimers();
  vi.clearAllMocks();
  useTaskLogStore.getState().setFocusedTask(null);
});

// manage:node starts a service's task, but its status and log need view:task:
// refused, the banner and the task dialog say so and ask no more, rather than
// reading "running" and polling the 403.
it.each<[string, () => ReactElement, number]>([
  ["the banner", () => <TaskProgressBanner clusterId="c1" upid={UPID} />, 0],
  [
    "the task dialog",
    () => {
      useTaskLogStore.getState().setFocusedTask({
        clusterId: "c1",
        upid: UPID,
        description: "Reload pveproxy",
      });
      return <TaskProgressDialog />;
    },
    1,
  ],
])("%s stops following a task it may not read", async (_name, ui, logReads) => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
  const refused = new ApiClientError(403, {
    error: "forbidden",
    message: "view:task",
  });
  vi.mocked(apiClient.get).mockRejectedValue(refused);
  vi.mocked(apiClient.list).mockRejectedValue(refused);
  renderWithProviders(ui());
  expect(await screen.findByText(/progress isn't shown/)).toBeInTheDocument();
  expect(screen.queryByText(/running/i)).not.toBeInTheDocument();
  await act(() => vi.advanceTimersByTimeAsync(10_000));
  expect(apiClient.get).toHaveBeenCalledTimes(1);
  expect(apiClient.list).toHaveBeenCalledTimes(logReads);
});
