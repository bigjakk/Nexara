import { beforeEach, describe, expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";
import { ApiClientError, apiClient } from "@/lib/api-client";
import { renderWithProviders } from "@/test/test-utils";
import { useTaskLogStore } from "@/stores/task-log-store";
import { TaskProgressDialog } from "./TaskProgressDialog";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

const UPID =
  "UPID:pve-01:0000A1B2:00000001:6A8CE407:authrealmsynctest:realm01:nexara@pve!tok01:";

beforeEach(() => {
  vi.clearAllMocks();
});

describe("TaskProgressDialog", () => {
  // A log the server refuses (a realm sync's dry run without manage:access) is
  // said to need a permission, not waited for forever.
  it("says a refused log needs a permission instead of waiting for it", async () => {
    vi.mocked(apiClient.get).mockResolvedValue({
      status: "running",
      exit_status: "",
    });
    vi.mocked(apiClient.list).mockRejectedValue(
      new ApiClientError(403, {
        error: "forbidden",
        message: "requires manage:access",
      }),
    );
    useTaskLogStore.setState({
      focusedTask: { clusterId: "c1", upid: UPID, description: "Realm sync" },
    });
    renderWithProviders(<TaskProgressDialog />);

    expect(
      await screen.findByText(
        "Reading this task's log needs a permission you do not have.",
      ),
    ).toBeInTheDocument();
    expect(
      screen.queryByText("Waiting for task log..."),
    ).not.toBeInTheDocument();
  });
});
