import { describe, it, expect, vi, beforeEach } from "vitest";
import { fireEvent, screen, waitFor } from "@testing-library/react";
import { renderWithProviders } from "@/test/test-utils";
import { apiClient } from "@/lib/api-client";
import {
  haStartEntries,
  removedClusterEntry,
} from "@/test/audit-entry.fixtures";
import type { AuditLogEntry } from "@/features/audit/api/audit-queries";
import { useTaskLogStore } from "@/stores/task-log-store";
import { useAuthStore } from "@/stores/auth-store";
import { TaskLogPanel } from "./TaskLogPanel";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

describe("TaskLogPanel", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    useTaskLogStore.setState({ panelOpen: true, focusedTask: null });
  });

  it("lists the entry of a removed cluster and opens or focuses it without asking for its task log", async () => {
    vi.mocked(apiClient.list).mockResolvedValue([removedClusterEntry]);
    const { queryClient } = renderWithProviders(<TaskLogPanel />);

    fireEvent.click(await screen.findByText(/linux01/));
    expect(await screen.findByText("vm / r1")).toBeInTheDocument();
    // The cluster is named in words in the column and in the row's details.
    expect(screen.getAllByText("cluster01 (removed)")).toHaveLength(2);

    // The expanded row mounted its log query, and for a cluster that is gone it never ran.
    const logs = queryClient
      .getQueryCache()
      .findAll({ queryKey: ["task-log"] });
    expect(logs.length).toBeGreaterThan(0);
    for (const q of logs) {
      expect(q.state.fetchStatus).toBe("idle");
      expect(q.state.status).toBe("pending");
    }
    expect(apiClient.list).toHaveBeenCalledTimes(1);

    // Focusing the task would open its log from that cluster as well.
    fireEvent.doubleClick(screen.getByText(/linux01/));
    expect(useTaskLogStore.getState().focusedTask).toBeNull();
  });

  it("marks an HA request and the HA manager's task, and says who asked for it", async () => {
    vi.mocked(apiClient.list).mockResolvedValue(haStartEntries);
    renderWithProviders(<TaskLogPanel />);

    expect(await screen.findByText("HA request")).toBeInTheDocument();
    expect(screen.getByText("HA manager · for Ops")).toBeInTheDocument();
  });

  // A task filed through the API is marked with who filed it, as a task
  // observed on Proxmox is marked PVE.
  // "Filed by" only until whoever ran the task takes its row over.
  it.each([
    ["still filed", "filed", "Filed by Alice"],
    ["whose task row is gone", undefined, "Filed by Alice"],
    ["taken over by the collector", "proxmox", "PVE"],
    ["taken over by Nexara", "nexara", null],
  ])("marks a filed task %s", async (_case, recorded, badge) => {
    vi.mocked(apiClient.list).mockResolvedValue([
      {
        ...removedClusterEntry,
        action: "task_recorded",
        details: "{}",
        user_display_name: "Alice",
        ...(recorded === undefined ? {} : { recorded_task_source: recorded }),
      },
    ]);
    renderWithProviders(<TaskLogPanel />);

    await screen.findByText("Task recorded");
    expect(screen.queryByText("Filed by Alice") !== null).toBe(
      badge === "Filed by Alice",
    );
    expect(screen.queryByText("PVE") !== null).toBe(badge === "PVE");
  });

  // A PBS task's entry sits under the server and names its task pbs_upid: it
  // opens to the server's own log, and an unknown outcome is not an error.
  it("opens a PBS task's entry to the PBS log and does not count an unknown outcome as an error", async () => {
    const upid =
      "UPID:pbs-01:0000ABCD:0001:0002:6500AAAA:garbage_collection:datastore01:nexara@pbs:";
    vi.mocked(apiClient.list).mockResolvedValue([
      {
        ...removedClusterEntry,
        id: "pbs1",
        cluster_removed: false,
        resource_type: "pbs_server",
        resource_id: "pbs-id-1",
        resource_name: "datastore01",
        action: "gc_triggered",
        details: JSON.stringify({ pbs_upid: upid }),
        task_status: "failed",
        task_exit_status: "unknown",
      },
    ]);
    vi.mocked(apiClient.get).mockResolvedValue({
      status: "stopped",
      exitstatus: "unknown",
    });
    vi.mocked(apiClient.page).mockResolvedValue({
      items: [{ n: 1, t: "starting garbage collection" }],
      total: 1,
    });
    renderWithProviders(<TaskLogPanel />);

    fireEvent.click(await screen.findByText(/datastore01/));
    expect(
      await screen.findByText("starting garbage collection"),
    ).toBeInTheDocument();
    expect(vi.mocked(apiClient.page).mock.calls[0]?.[0]).toBe(
      `/api/v1/pbs-servers/pbs-id-1/tasks/${encodeURIComponent(upid)}/log?test_status=true`,
    );
    expect(
      screen.getByRole("button", { name: "0 errors" }),
    ).toBeInTheDocument();
  });

  // Stop is offered on a running PBS task to whoever may manage the server's backups.
  it.each([
    [["manage:backup"], true],
    [["view:backup"], false],
  ])(
    "with %j a running PBS task offers Stop: %s",
    async (globalPermissions, offered) => {
      useAuthStore.setState({ globalPermissions });
      vi.mocked(apiClient.list).mockResolvedValue([
        {
          ...removedClusterEntry,
          id: "pbs2",
          cluster_removed: false,
          resource_type: "pbs_server",
          resource_id: "pbs-id-1",
          resource_name: "datastore01",
          action: "verify_triggered",
          details: JSON.stringify({
            pbs_upid:
              "UPID:pbs-01:0000ABCD:0001:0002:6500AAAA:verificationjob:datastore01:nexara@pbs:",
          }),
          task_status: "running",
          task_exit_status: "",
        },
      ]);
      vi.mocked(apiClient.get).mockResolvedValue({ status: "running" });
      vi.mocked(apiClient.page).mockResolvedValue({ items: [], total: 0 });
      renderWithProviders(<TaskLogPanel />);

      fireEvent.click(await screen.findByText(/datastore01/));
      await screen.findByText("No log data.");
      expect(screen.queryByRole("button", { name: "Stop" }) !== null).toBe(
        offered,
      );
    },
  );

  describe("running tasks and the error filter", () => {
    const row = (
      name: string,
      createdAt: string,
      over: Partial<AuditLogEntry>,
    ): AuditLogEntry => ({
      ...removedClusterEntry,
      id: name,
      cluster_removed: false,
      details: JSON.stringify({ upid: `UPID:${name}` }),
      created_at: createdAt,
      resource_name: name,
      ...over,
    });
    const completed = row("linux03", "2026-09-01T12:00:00Z", {
      task_status: "completed",
    });
    const entries = [
      completed,
      row("linux02", "2026-09-01T11:00:00Z", { task_status: "failed" }),
      row("linux01", "2026-09-01T10:00:00Z", { task_status: "running" }),
    ];
    const shown = () =>
      screen
        .queryAllByText(/linux0\d/)
        .map((el) => /linux0\d/.exec(el.textContent)?.[0]);

    beforeEach(() => {
      vi.mocked(apiClient.get).mockResolvedValue({
        status: "running",
        exit_status: "",
      });
    });

    it("lists a running task first and filters on the error count without collapsing", async () => {
      vi.mocked(apiClient.list).mockResolvedValue(entries);
      renderWithProviders(<TaskLogPanel />);
      // Pinned once its status poll has confirmed it.
      await waitFor(() => {
        expect(shown()).toEqual(["linux01", "linux03", "linux02"]);
      });

      fireEvent.click(screen.getByRole("button", { name: "1 error" }));
      expect(shown()).toEqual(["linux02"]);
      expect(useTaskLogStore.getState().panelOpen).toBe(true);

      fireEvent.click(screen.getByRole("button", { name: "Others" }));
      expect(shown()).toEqual(["linux01", "linux03"]);

      // The selected segment toggles back to everything.
      fireEvent.click(screen.getByRole("button", { name: "Others" }));
      expect(shown()).toHaveLength(3);
    });

    it("unpins a task whose status poll starts failing", async () => {
      vi.mocked(apiClient.list).mockResolvedValue(entries);
      const { queryClient } = renderWithProviders(<TaskLogPanel />);
      await waitFor(() => {
        expect(shown()[0]).toBe("linux01");
      });

      vi.mocked(apiClient.get).mockRejectedValue(new Error("no route to host"));
      await queryClient.refetchQueries({ queryKey: ["clusters"] });
      await waitFor(() => {
        expect(shown()[0]).toBe("linux03");
      });
    });

    it("keeps a task's failure when a refetch fails after it stopped", async () => {
      vi.mocked(apiClient.list).mockResolvedValue([
        row("linux01", "2026-09-01T10:00:00Z", { task_status: "running" }),
        row("linux02", "2026-09-01T11:00:00Z", { task_status: "running" }),
      ]);
      vi.mocked(apiClient.get).mockImplementation((path) =>
        Promise.resolve(
          path.includes("linux02")
            ? { status: "stopped", exit_status: "disk full" }
            : { status: "running", exit_status: "" },
        ),
      );
      const { queryClient } = renderWithProviders(<TaskLogPanel />);
      await screen.findByRole("button", { name: "1 error" });
      await waitFor(() => {
        expect(shown()[0]).toBe("linux01");
      });

      vi.mocked(apiClient.get).mockRejectedValue(new Error("no route to host"));
      await queryClient.refetchQueries({ queryKey: ["clusters"] });
      // linux01 unpinning is the sign the failed refetches have reached the screen.
      await waitFor(() => {
        expect(shown()[0]).toBe("linux02");
      });
      expect(
        screen.getByRole("button", { name: "1 error" }),
      ).toBeInTheDocument();
    });

    it("opens a collapsed drawer on the list that was asked for", async () => {
      vi.mocked(apiClient.list).mockResolvedValue(entries);
      useTaskLogStore.setState({ panelOpen: false });
      renderWithProviders(<TaskLogPanel />);

      fireEvent.click(await screen.findByRole("button", { name: "1 error" }));
      expect(useTaskLogStore.getState().panelOpen).toBe(true);
      expect(shown()).toEqual(["linux02"]);
    });

    it("names the running task on the collapsed strip", async () => {
      vi.mocked(apiClient.list).mockResolvedValue(entries);
      useTaskLogStore.setState({ panelOpen: false });
      renderWithProviders(<TaskLogPanel />);

      // The list is closed, so the strip's one line is all that names a guest.
      await waitFor(() => {
        expect(shown()).toEqual(["linux01"]);
      });
      expect(screen.getByText(/1 running/)).toBeInTheDocument();
    });

    it("counts an error with no task behind it, and filters to it", async () => {
      vi.mocked(apiClient.list).mockResolvedValue([
        completed,
        row("linux04", "2026-09-01T11:00:00Z", {
          action: "tls_fingerprint_mismatch",
          details: JSON.stringify({ error: "certificate changed" }),
        }),
      ]);
      renderWithProviders(<TaskLogPanel />);

      fireEvent.click(await screen.findByRole("button", { name: "1 error" }));
      expect(shown()).toEqual(["linux04"]);
    });

    it("claims no count until the feed has answered", async () => {
      vi.mocked(apiClient.list).mockRejectedValue(new Error("bad gateway"));
      const { queryClient } = renderWithProviders(<TaskLogPanel />);

      await waitFor(() => {
        expect(queryClient.getQueryState(["recent-activity"])?.status).toBe(
          "error",
        );
      });
      expect(
        screen.getByRole("button", { name: "Errors" }),
      ).toBeInTheDocument();
    });

    it("keeps the filter with no errors to count, says so when it matches nothing, and leaves the way back", async () => {
      vi.mocked(apiClient.list).mockResolvedValue([completed]);
      renderWithProviders(<TaskLogPanel />);
      await screen.findByText(/linux03/);

      fireEvent.click(screen.getByRole("button", { name: "0 errors" }));
      expect(
        screen.getByText("No recent activity matches this filter"),
      ).toBeInTheDocument();
      expect(screen.getByRole("button", { name: "All" })).toBeInTheDocument();
    });
  });
});
