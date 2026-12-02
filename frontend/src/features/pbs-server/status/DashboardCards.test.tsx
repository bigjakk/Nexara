import { beforeEach, describe, expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";
import { renderWithProviders } from "@/test/test-utils";
import { grantPermissions } from "@/test/permissions";
import { setupUser } from "@/test/user";
import { apiClient } from "@/lib/api-client";
import { RunningTasksCard } from "./RunningTasksCard";
import { TaskSummaryCard } from "./TaskSummaryCard";
import { tasksLink } from "./summary";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

const UPID =
  "UPID:pbs01:0000AAAA:00000001:00000002:6553F100:backup:datastore01:alice@pbs:";

beforeEach(() => {
  vi.clearAllMocks();
  grantPermissions("view:backup", "manage:backup");
});

describe("RunningTasksCard", () => {
  it("lists the running tasks and opens one in the task dialog", async () => {
    vi.mocked(apiClient.list).mockResolvedValue([
      {
        upid: UPID,
        node: "pbs01",
        pid: 1,
        starttime: 1_700_000_000,
        worker_type: "backup",
        user: "alice@pbs",
      },
    ]);
    vi.mocked(apiClient.get).mockResolvedValue({
      upid: UPID,
      status: "running",
      type: "backup",
      starttime: 1_700_000_000,
    });
    vi.mocked(apiClient.page).mockResolvedValue({ items: [], total: 0 });
    const user = setupUser();
    renderWithProviders(<RunningTasksCard pbsId="p1" />);

    await user.click(await screen.findByText("backup datastore01"));
    expect(await screen.findByRole("dialog")).toHaveTextContent(UPID);
    expect(
      vi.mocked(apiClient.list).mock.calls.map((c) => String(c[0])),
    ).toContain("/api/v1/pbs-servers/p1/tasks?running=true&limit=100");
  });
});

describe("TaskSummaryCard", () => {
  it("links a count to the Tasks tab filtered to that type and result", async () => {
    vi.mocked(apiClient.get).mockResolvedValue({
      days: 30,
      counts: { verify: { ok: 0, warning: 0, error: 3 } },
      longest: [],
      since: 1_700_000_000,
      truncated: false,
    });
    renderWithProviders(<TaskSummaryCard pbsId="p1" />);

    const link = await screen.findByRole("link", { name: "3" });
    expect(link).toHaveAttribute(
      "href",
      "/backup/pbs/p1?tab=tasks&type=verif&result=error&since=1700000000",
    );
    expect(tasksLink("p1", "verif", "error", 1_700_000_000)).toBe(
      "/backup/pbs/p1?tab=tasks&type=verif&result=error&since=1700000000",
    );
  });
});
