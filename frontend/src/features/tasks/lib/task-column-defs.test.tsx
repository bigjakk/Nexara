import { describe, expect, it } from "vitest";
import { render, screen } from "@testing-library/react";
import { renderWithProviders } from "@/test/test-utils";
import type { TaskRecord } from "../api/tasks-queries";
import { TASK_COLUMNS } from "./task-column-defs";
import type { TaskCellCtx } from "./task-columns";

// A task filed through the API is marked with who filed it, as an observed
// Proxmox task is marked PVE.
describe("task columns", () => {
  it("marks a filed task's description with who filed it", () => {
    const task: TaskRecord = {
      id: "t1",
      cluster_id: "c1",
      upid: "UPID:pve-01:1:2:3:qmstart:101:alice@pve:",
      description: "",
      status: "running",
      exit_status: "",
      node: "pve-01",
      task_type: "qmstart",
      source: "filed",
      filed_by: "Alice",
      progress: null,
      started_at: "2026-11-16T10:00:00Z",
      finished_at: null,
    };
    const ctx: TaskCellCtx = {
      clusterName: "cluster01",
      vmName: "",
      display: "running",
      progress: null,
      expanded: false,
    };
    const description = TASK_COLUMNS.find((c) => c.key === "description");
    render(<>{description?.cell(task, ctx)}</>);
    expect(screen.getByText("Filed by Alice")).toBeInTheDocument();
  });

  // A task on a PBS server has no cluster: its cell names the server and links
  // to the server's Tasks tab.
  it("links a PBS task's cluster cell to its server's Tasks tab", () => {
    const task: TaskRecord = {
      id: "t2",
      cluster_id: "",
      pbs_server_id: "p1",
      pbs_server_name: "pbs01",
      upid: "UPID:pbs-01:1:2:3:4:verify:datastore01:alice@pbs:",
      description: "Verify datastore datastore01",
      status: "running",
      exit_status: "",
      node: "pbs-01",
      task_type: "verify",
      source: "nexara",
      progress: null,
      started_at: "2026-11-16T10:00:00Z",
      finished_at: null,
    };
    const ctx: TaskCellCtx = {
      clusterName: "PBS · pbs01",
      vmName: "",
      display: "running",
      progress: null,
      expanded: false,
    };
    const cluster = TASK_COLUMNS.find((c) => c.key === "cluster");
    renderWithProviders(<>{cluster?.cell(task, ctx)}</>);
    expect(screen.getByRole("link", { name: "PBS · pbs01" })).toHaveAttribute(
      "href",
      "/backup/pbs/p1?tab=tasks",
    );
  });
});
