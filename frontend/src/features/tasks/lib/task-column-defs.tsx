/**
 * How each task column renders.
 *
 * Split from task-columns.ts so that module stays JSX-free: these are the only
 * exports that need a renderer, and keeping the hooks and derivations out of a
 * .tsx keeps fast refresh working for both halves.
 */
import { Link } from "react-router-dom";
import { ChevronDown, CircleHelp, Loader2, XCircle } from "lucide-react";
import {
  STATUS_LABEL,
  type DisplayStatus,
} from "@/components/layout/task-status";
import { PVESourceBadge } from "@/components/PVESourceBadge";
import { TaskProgressCell } from "@/components/TaskProgressCell";
import type { ColumnDef } from "@/hooks/useColumnLayout";
import type { TaskRecord } from "../api/tasks-queries";
import type { TaskCellCtx, TaskSortKey } from "./task-columns";
import { DateTime } from "@/components/DateTime";

/** A plain render helper rather than a component, so this module exports only
 *  data and fast refresh treats it as such. A finished task gets no mark, only
 *  the space one takes, so the dates stay in a column. */
function statusIcon(status: DisplayStatus) {
  if (status === "running")
    return <Loader2 className="h-3.5 w-3.5 shrink-0 animate-spin text-info" />;
  if (status === "ok")
    return <span aria-hidden="true" className="w-3.5 shrink-0" />;
  if (status === "unknown")
    return (
      <CircleHelp className="h-3.5 w-3.5 shrink-0 text-muted-foreground" />
    );
  return <XCircle className="h-3.5 w-3.5 shrink-0 text-red-500" />;
}

/** Colour is state: a task in flight and a failed one, never a finished one. */
export const STATUS_TEXT: Record<DisplayStatus, string> = {
  running: "font-medium text-info",
  ok: "text-muted-foreground",
  failed: "font-medium text-red-700 dark:text-red-400",
  unknown: "text-muted-foreground",
};

/**
 * Every column both task tables can render — the guest-scoped set, VM included.
 *
 * Sorting is SERVER-side (see TaskSortKey), so these declare `sortable: true`
 * but no `sortValue`: the ordering is a query parameter, and re-sorting the
 * delivered page on top of the server's answer is exactly the bug server-side
 * sorting exists to avoid. They are declared here so the header row and every
 * body row are generated from one ordered list, which is what lets a dragged
 * column take its values with it.
 */
export const TASK_COLUMNS_WITH_VM: ColumnDef<
  TaskRecord,
  TaskSortKey,
  TaskCellCtx
>[] = [
  {
    key: "started",
    label: "Started",
    width: 230,
    sortable: true,
    cell: (task, ctx) => (
      <div className="flex items-center gap-1.5 whitespace-nowrap text-muted-foreground">
        <ChevronDown
          className={`h-3 w-3 shrink-0 text-muted-foreground transition-transform ${ctx.expanded ? "" : "-rotate-90"}`}
        />
        {statusIcon(ctx.display)}
        <DateTime value={task.started_at} />
      </div>
    ),
  },
  {
    key: "cluster",
    label: "Cluster",
    width: 115,
    sortable: true,
    // A PBS task names its server, which its Tasks tab shows.
    cell: (task, ctx) =>
      task.pbs_server_id ? (
        <Link
          to={`/backup/pbs/${task.pbs_server_id}?tab=tasks`}
          className="underline-offset-2 hover:underline"
          onClick={(e) => {
            e.stopPropagation();
          }}
        >
          {ctx.clusterName}
        </Link>
      ) : (
        ctx.clusterName
      ),
  },
  {
    key: "type",
    label: "Type",
    width: 125,
    sortable: true,
    cell: (task) => (
      <span className="font-mono text-xs">{task.task_type || "—"}</span>
    ),
  },
  {
    key: "description",
    label: "Description",
    width: 260,
    sortable: true,
    cell: (task) => (
      <div className="flex items-center gap-2">
        <PVESourceBadge source={task.source} filedBy={task.filed_by} />
        <span className="truncate">{task.description || task.upid}</span>
      </div>
    ),
  },
  {
    key: "vm",
    label: "VM",
    width: 170,
    sortable: true,
    cell: (_task, ctx) => ctx.vmName,
  },
  {
    key: "node",
    label: "Node",
    width: 110,
    sortable: true,
    cell: (task) => (
      <span className="text-muted-foreground">{task.node || "—"}</span>
    ),
  },
  {
    key: "progress",
    label: "Progress",
    width: 120,
    sortable: true,
    // A finished task needs no picture: the Status column beside it says so.
    cell: (_task, ctx) =>
      ctx.display === "ok" ? (
        <span className="text-muted-foreground/60">—</span>
      ) : (
        <TaskProgressCell display={ctx.display} value={ctx.progress} />
      ),
  },
  {
    key: "status",
    label: "Status",
    width: 110,
    sortable: true,
    cell: (_task, ctx) => (
      <span className={STATUS_TEXT[ctx.display]}>
        {STATUS_LABEL[ctx.display]}
      </span>
    ),
  },
];

/**
 * The Events-page set: the same columns without VM, which only a guest-scoped
 * view can fill.
 *
 * Filtered once at module scope rather than per render. Not because
 * useColumnLayout would break — it reconciles on the joined column KEYS, not on
 * the array's identity, so an equal-but-fresh array costs only a few recomputed
 * memos. It is useDataTable that needs a stable reference, for the accessors it
 * memoises on `[columns]`; these two tables sort server-side and use
 * useColumnLayout directly, so they never hit that. Module scope is simply
 * where a constant belongs.
 *
 * The two tables persist their layouts under different ids, so they are
 * genuinely different tables rather than one with a column hidden.
 */
export const TASK_COLUMNS = TASK_COLUMNS_WITH_VM.filter((c) => c.key !== "vm");
