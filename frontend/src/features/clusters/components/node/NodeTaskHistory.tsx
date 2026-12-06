import { Fragment, useEffect, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import {
  ChevronDown,
  ChevronLeft,
  ChevronRight,
  RefreshCw,
} from "lucide-react";
import { DateTime } from "@/components/DateTime";
import { DetailField } from "@/components/DetailField";
import { DownloadTaskLogButton } from "@/components/DownloadTaskLogButton";
import { ExpandedDetailRow } from "@/components/ExpandedDetailRow";
import { DefGrid, Panel } from "@/components/page/Panel";
import { StopTaskButton } from "@/components/StopTaskButton";
import { TaskLogSection } from "@/components/TaskLogSection";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { StateText } from "@/features/backup/components/StateText";
import { useTaskLog, useTaskStatus } from "@/features/tasks/api/tasks-queries";
import {
  NODE_TASK_PAGE_SIZE,
  isNodeTaskRunning,
  useNodeTaskPage,
  type NodeTaskFilters,
  type NodeTaskRow,
} from "../../api/node-task-queries";

const RESULTS = [
  ["ok", "OK"],
  ["warning", "Warnings"],
  ["error", "Errors"],
  ["unknown", "Unknown"],
] as const;

/** A date input's value as the Unix second its day starts at (local time). */
function dayStart(day: string): number | undefined {
  if (day === "") return undefined;
  return Math.floor(new Date(`${day}T00:00:00`).getTime() / 1000);
}

/** The last second of the day, as Proxmox's Until takes it (a DST day is not 24 hours). */
function dayEnd(day: string): number | undefined {
  if (day === "") return undefined;
  const next = new Date(`${day}T00:00:00`);
  next.setDate(next.getDate() + 1);
  return Math.floor(next.getTime() / 1000) - 1;
}

/** What a task's status says, as PVE words it: OK, WARNINGS: n, or the error. */
function outcomeOf(task: NodeTaskRow): "running" | "ok" | "warn" | "bad" {
  if (isNodeTaskRunning(task)) return "running";
  if (task.status === "OK") return "ok";
  if (task.status.startsWith("WARNINGS")) return "warn";
  return "bad";
}

function TaskLog({
  clusterId,
  upid,
  stopped,
}: {
  clusterId: string;
  upid: string;
  stopped: boolean;
}) {
  const queryClient = useQueryClient();
  const { data, isLoading, isError } = useTaskLog(clusterId, upid, true);
  // An open running row is followed until Proxmox says it has stopped (a Stop
  // lands here too): then the list and the log are read again.
  const status = useTaskStatus(clusterId, stopped ? null : upid);
  const ended = !stopped && status.data?.status === "stopped";
  useEffect(() => {
    if (!ended) return;
    void queryClient.invalidateQueries({
      queryKey: ["clusters", clusterId, "node-tasks"],
    });
    void queryClient.invalidateQueries({
      queryKey: ["task-log", clusterId, upid],
    });
  }, [ended, clusterId, upid, queryClient]);
  return (
    <>
      <div className="flex flex-wrap items-center gap-2">
        <StopTaskButton clusterId={clusterId} upid={upid} running={!stopped} />
        <DownloadTaskLogButton
          clusterId={clusterId}
          upid={upid}
          stopped={stopped}
        />
      </div>
      <TaskLogSection lines={data} isLoading={isLoading} isError={isError} />
    </>
  );
}

/**
 * A node's Task History, read from Proxmox's own archive rather than from what
 * Nexara ingested: filtered by day, type, result, user and guest, 50 to a page,
 * and a row opens the task's log.
 */
export function NodeTaskHistory({
  clusterId,
  nodeName,
}: {
  clusterId: string;
  nodeName: string;
}) {
  const [view, setView] = useState<{ filters: NodeTaskFilters; start: number }>(
    { filters: {}, start: 0 },
  );
  const { filters, start } = view;
  const [expanded, setExpanded] = useState<string | null>(null);
  const [user, setUser] = useState("");
  const [type, setType] = useState("");
  const [vmid, setVmid] = useState("");

  const { data, isLoading, isError, isPlaceholderData, refetch, isFetching } =
    useNodeTaskPage(clusterId, nodeName, filters, start);
  const tasks = data?.items ?? [];
  const total = data?.total ?? 0;
  const hasMore = total > start + tasks.length;

  // A change of filter starts again at the first page, in one update.
  const filter = (patch: Partial<NodeTaskFilters>) => {
    setView({ filters: { ...filters, ...patch }, start: 0 });
  };
  const selectClass =
    "h-8 rounded-md border bg-transparent px-2 text-sm outline-hidden focus-visible:ring-2 focus-visible:ring-ring";

  return (
    <Panel
      flush
      title="Task History"
      aside={
        tasks.length > 0
          ? `${String(start + 1)}-${String(start + tasks.length)} of ${String(total)}`
          : undefined
      }
      actions={
        <>
          <label className="flex items-center gap-1.5 text-xs text-muted-foreground">
            Since
            <Input
              type="date"
              aria-label="Since"
              onChange={(e) => {
                filter({ since: dayStart(e.target.value) });
              }}
              className="h-8 w-36"
            />
          </label>
          <label className="flex items-center gap-1.5 text-xs text-muted-foreground">
            Until
            <Input
              type="date"
              aria-label="Until"
              onChange={(e) => {
                filter({ until: dayEnd(e.target.value) });
              }}
              className="h-8 w-36"
            />
          </label>
          <Input
            aria-label="Task type"
            placeholder="Task type"
            value={type}
            onChange={(e) => {
              setType(e.target.value);
            }}
            onBlur={() => {
              if (type !== (filters.typefilter ?? "")) {
                filter({ typefilter: type || undefined });
              }
            }}
            onKeyDown={(e) => {
              if (e.key === "Enter") filter({ typefilter: type || undefined });
            }}
            className="h-8 w-32"
          />
          <select
            aria-label="Task result"
            className={selectClass}
            value={filters.statusfilter ?? ""}
            onChange={(e) => {
              filter({ statusfilter: e.target.value || undefined });
            }}
          >
            <option value="">All results</option>
            {RESULTS.map(([value, label]) => (
              <option key={value} value={value}>
                {label}
              </option>
            ))}
          </select>
          <Input
            aria-label="User name"
            placeholder="User name"
            value={user}
            onChange={(e) => {
              setUser(e.target.value);
            }}
            onBlur={() => {
              if (user !== (filters.userfilter ?? "")) {
                filter({ userfilter: user || undefined });
              }
            }}
            onKeyDown={(e) => {
              if (e.key === "Enter") filter({ userfilter: user || undefined });
            }}
            className="h-8 w-32"
          />
          <Input
            aria-label="VMID"
            placeholder="VMID"
            inputMode="numeric"
            value={vmid}
            onChange={(e) => {
              setVmid(e.target.value);
            }}
            onBlur={() => {
              const n = /^\d+$/.test(vmid) ? Number(vmid) : undefined;
              if (n !== filters.vmid) filter({ vmid: n });
            }}
            onKeyDown={(e) => {
              if (e.key === "Enter") {
                filter({ vmid: /^\d+$/.test(vmid) ? Number(vmid) : undefined });
              }
            }}
            className="h-8 w-24"
          />
          <Button
            variant="outline"
            size="sm"
            aria-label="Reload"
            disabled={isFetching}
            onClick={() => {
              void refetch();
            }}
          >
            <RefreshCw className="h-4 w-4" />
          </Button>
          <label className="flex items-center gap-1.5 text-sm">
            <input
              type="checkbox"
              checked={filters.running === true}
              onChange={(e) => {
                filter({ running: e.target.checked || undefined });
              }}
            />
            Running too
          </label>
        </>
      }
    >
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead className="w-8" />
            <TableHead>Task</TableHead>
            <TableHead>User</TableHead>
            <TableHead>Status</TableHead>
            <TableHead>Started</TableHead>
            <TableHead>Ended</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody className={isPlaceholderData ? "opacity-60" : undefined}>
          {tasks.length === 0 && (
            <TableRow>
              <TableCell
                colSpan={6}
                className="py-8 text-center text-sm text-muted-foreground"
              >
                {isLoading
                  ? "Loading tasks..."
                  : isError
                    ? "Could not read the node's tasks."
                    : "No tasks. Proxmox shows others' tasks only to a token with Sys.Audit on the node."}
              </TableCell>
            </TableRow>
          )}
          {tasks.map((task) => {
            const open = expanded === task.upid;
            const outcome = outcomeOf(task);
            return (
              <Fragment key={task.upid}>
                <TableRow
                  className="cursor-pointer"
                  onClick={() => {
                    setExpanded(open ? null : task.upid);
                  }}
                >
                  <TableCell className="pr-0 text-muted-foreground">
                    {open ? (
                      <ChevronDown className="h-4 w-4" />
                    ) : (
                      <ChevronRight className="h-4 w-4" />
                    )}
                  </TableCell>
                  <TableCell className="font-mono text-[12.5px]">
                    <span className="font-medium">{task.type}</span>
                    {task.id !== "" && (
                      <span className="ml-2 text-muted-foreground">
                        {task.id}
                      </span>
                    )}
                  </TableCell>
                  <TableCell>{task.user}</TableCell>
                  <TableCell className="max-w-[20rem]">
                    {outcome === "running" && (
                      <StateText tone="running">Running</StateText>
                    )}
                    {outcome === "ok" && <StateText tone="ok">OK</StateText>}
                    {outcome === "warn" && (
                      <StateText tone="warn" title={task.status}>
                        {task.status}
                      </StateText>
                    )}
                    {outcome === "bad" && (
                      <StateText tone="bad" title={task.status}>
                        {task.status}
                      </StateText>
                    )}
                  </TableCell>
                  <TableCell className="whitespace-nowrap">
                    <DateTime value={task.starttime * 1000} fallback="-" />
                  </TableCell>
                  <TableCell className="whitespace-nowrap">
                    {task.endtime > 0 ? (
                      <DateTime value={task.endtime * 1000} fallback="-" />
                    ) : (
                      "-"
                    )}
                  </TableCell>
                </TableRow>
                {open && (
                  <ExpandedDetailRow colSpan={6}>
                    <DefGrid>
                      <DetailField label="UPID" variant="mono">
                        {task.upid}
                      </DetailField>
                    </DefGrid>
                    <TaskLog
                      clusterId={clusterId}
                      upid={task.upid}
                      stopped={outcome !== "running"}
                    />
                  </ExpandedDetailRow>
                )}
              </Fragment>
            );
          })}
        </TableBody>
      </Table>

      {(start > 0 || hasMore) && (
        <div className="flex items-center justify-between border-t px-[18px] pt-3">
          <span className="text-[12.5px] text-muted-foreground">
            Page {Math.floor(start / NODE_TASK_PAGE_SIZE) + 1}
          </span>
          <div className="flex gap-1">
            <Button
              aria-label="Previous page"
              variant="outline"
              size="sm"
              disabled={start === 0}
              onClick={() => {
                setView({
                  filters,
                  start: Math.max(0, start - NODE_TASK_PAGE_SIZE),
                });
              }}
            >
              <ChevronLeft className="h-4 w-4" />
            </Button>
            <Button
              aria-label="Next page"
              variant="outline"
              size="sm"
              disabled={!hasMore}
              onClick={() => {
                setView({ filters, start: start + NODE_TASK_PAGE_SIZE });
              }}
            >
              <ChevronRight className="h-4 w-4" />
            </Button>
          </div>
        </div>
      )}
    </Panel>
  );
}
