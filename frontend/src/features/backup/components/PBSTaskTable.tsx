import { Fragment, useState } from "react";
import { useTranslation } from "react-i18next";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { ChevronRight, ChevronDown, ChevronLeft, Download } from "lucide-react";
import { DetailField } from "@/components/DetailField";
import { ExpandedDetailRow } from "@/components/ExpandedDetailRow";
import { DefGrid, Panel } from "@/components/page/Panel";
import {
  PBS_TASK_PAGE_SIZE,
  usePBSTaskLog,
  usePBSTaskPage,
  type PBSTaskFilters,
} from "../api/backup-queries";
import {
  useDownloadPBSTaskLog,
  useFollowPBSTask,
} from "../api/pbs-task-queries";
import { pbsTaskOutcome, pbsWorkerId } from "../lib/pbs-live-tasks";
import { StateText } from "./StateText";
import { DateTime } from "@/components/DateTime";
import { epochToDateInput } from "@/lib/format";
import { StopTaskButton } from "@/components/StopTaskButton";

/** The task types PBS lists, as the substring its type filter matches. */
const TASK_TYPES = [
  "backup",
  "garbage_collection",
  "prune",
  "prunejob",
  "reader",
  "sync",
  "syncjob",
  "verify",
  "verificationjob",
  "logrotate",
];

/** The results PBS's own Task Result filter offers (statusfilter). */
const RESULTS = [
  ["ok", "OK"],
  ["unknown", "Unknown"],
  ["warning", "Warnings"],
  ["error", "Errors"],
] as const;

/** A date input's value as the Unix second its day starts at (local time). */
function dayStart(day: string): number | undefined {
  if (day === "") return undefined;
  return Math.floor(new Date(`${day}T00:00:00`).getTime() / 1000);
}

/** The day's end for Until, as PBS's own Tasks view takes it: the start of the next day. */
function dayEnd(day: string): number | undefined {
  const start = dayStart(day);
  if (start === undefined) return undefined;
  const next = new Date(`${day}T00:00:00`);
  next.setDate(next.getDate() + 1);
  return Math.floor(next.getTime() / 1000);
}

function formatTime(unix: number) {
  return <DateTime value={unix * 1000} fallback="-" />;
}

function formatDuration(start: number, end?: number): string {
  if (!end) return "running";
  const secs = end - start;
  if (secs < 60) return `${String(secs)}s`;
  const m = Math.floor(secs / 60);
  const s = secs % 60;
  return `${String(m)}m ${String(s)}s`;
}

/**
 * A task's log, its last 5,000 lines when longer. Once the task has stopped it
 * offers Download, the whole log as a file, as PBS's task viewer does.
 */
export function TaskLogPanel({
  pbsId,
  upid,
  stopped,
}: {
  pbsId: string;
  upid: string;
  stopped: boolean;
}) {
  const { t } = useTranslation("common");
  const { data, isLoading } = usePBSTaskLog(pbsId, upid);
  const download = useDownloadPBSTaskLog();

  if (isLoading) {
    return <p className="py-2 text-xs text-muted-foreground">Loading log...</p>;
  }

  const entries = data?.items ?? [];
  const downloadButton = stopped && (
    <Button
      variant="outline"
      size="sm"
      disabled={download.isPending}
      onClick={(e) => {
        e.stopPropagation();
        download.mutate({ pbsId, upid });
      }}
    >
      <Download className="mr-1 h-3 w-3" />
      {t("download")}
    </Button>
  );
  if (entries.length === 0) {
    return (
      <div className="flex flex-wrap items-center justify-between gap-2">
        <p className="py-2 text-xs text-muted-foreground">No log data.</p>
        {downloadButton}
      </div>
    );
  }
  const total = data?.total ?? entries.length;
  const cut = total > entries.length;

  return (
    <>
      {(cut || stopped) && (
        <div className="flex flex-wrap items-center justify-between gap-2">
          <p className="py-1 text-xs text-muted-foreground">
            {cut && (
              <>
                Showing the last {entries.length.toLocaleString()} of{" "}
                {total.toLocaleString()} lines.
              </>
            )}
          </p>
          {downloadButton}
        </div>
      )}
      <pre className="max-h-64 overflow-auto rounded-[7px] bg-foreground/[0.05] p-3 font-mono text-xs leading-relaxed">
        {entries.map((e) => e.t).join("\n")}
      </pre>
    </>
  );
}

/**
 * A Tasks row's log. A running task is followed as PBS's task viewer follows
 * it (useFollowPBSTask), so its log grows until it ends, and the row's status
 * with it.
 */
function TaskRowLog({
  pbsId,
  upid,
  running,
}: {
  pbsId: string;
  upid: string;
  running: boolean;
}) {
  useFollowPBSTask(pbsId, upid, running);
  return <TaskLogPanel pbsId={pbsId} upid={upid} stopped={!running} />;
}

interface PBSTaskTableProps {
  pbsId: string;
  /** The server's datastores, for the Datastore filter. */
  datastores: readonly string[];
  /** Whether the caller may stop a task (manage:backup on the server). */
  canManage: boolean;
  /** Filters the table opens with, e.g. from a Task Summary count. */
  initialFilters?: PBSTaskFilters | undefined;
}

const NO_FILTERS: PBSTaskFilters = {};

export function PBSTaskTable({
  pbsId,
  datastores,
  canManage,
  initialFilters,
}: PBSTaskTableProps) {
  const [expanded, setExpanded] = useState<Set<string>>(new Set());
  // The offset is part of the same state as the filters, so a change of filter
  // starts again at the first page in the one update.
  const [view, setView] = useState({
    filters: initialFilters ?? NO_FILTERS,
    start: 0,
  });
  const [since, setSince] = useState(epochToDateInput(initialFilters?.since));
  const [until, setUntil] = useState("");
  const [user, setUser] = useState(initialFilters?.userfilter ?? "");
  const { filters, start } = view;

  const { data, isLoading, isError, isPlaceholderData } = usePBSTaskPage(
    pbsId,
    filters,
    start,
  );
  const tasks = data?.items ?? [];
  const total = data?.total ?? 0;
  const hasMore = total > start + tasks.length;

  const filter = (patch: Partial<PBSTaskFilters>) => {
    setView({ filters: { ...filters, ...patch }, start: 0 });
  };
  const filtered = Object.values(filters).some(
    (v) => v !== undefined && v !== false && v !== "",
  );

  const toggleExpand = (upid: string) => {
    setExpanded((prev) => {
      const next = new Set(prev);
      if (next.has(upid)) {
        next.delete(upid);
      } else {
        next.add(upid);
      }
      return next;
    });
  };

  const selectClass =
    "h-8 rounded-md border bg-transparent px-2 text-sm outline-hidden focus-visible:ring-2 focus-visible:ring-ring";

  return (
    <Panel
      flush
      title="Tasks"
      aside={
        tasks.length > 0
          ? `${String(start + 1)}-${String(start + tasks.length)}`
          : undefined
      }
      actions={
        <>
          <label className="flex items-center gap-1.5 text-xs text-muted-foreground">
            Since
            <Input
              type="date"
              aria-label="Since"
              value={since}
              max={until === "" ? undefined : until}
              onChange={(e) => {
                setSince(e.target.value);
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
              value={until}
              min={since === "" ? undefined : since}
              onChange={(e) => {
                setUntil(e.target.value);
                filter({ until: dayEnd(e.target.value) });
              }}
              className="h-8 w-36"
            />
          </label>
          <select
            aria-label="Datastore"
            className={selectClass}
            value={filters.store ?? ""}
            onChange={(e) => {
              filter({ store: e.target.value || undefined });
            }}
          >
            <option value="">All datastores</option>
            {datastores.map((store) => (
              <option key={store} value={store}>
                {store}
              </option>
            ))}
          </select>
          <select
            aria-label="Task type"
            className={selectClass}
            value={filters.typefilter ?? ""}
            onChange={(e) => {
              filter({ typefilter: e.target.value || undefined });
            }}
          >
            <option value="">All types</option>
            {(filters.typefilter === undefined ||
            TASK_TYPES.includes(filters.typefilter)
              ? TASK_TYPES
              : [...TASK_TYPES, filters.typefilter]
            ).map((type) => (
              <option key={type} value={type}>
                {type}
              </option>
            ))}
          </select>
          <Input
            aria-label="User"
            placeholder="User"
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
              if (e.key === "Enter") {
                filter({ userfilter: user || undefined });
              }
            }}
            className="h-8 w-36"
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
          <label className="flex items-center gap-1.5 text-sm">
            <input
              type="checkbox"
              checked={filters.running === true}
              onChange={(e) => {
                filter({ running: e.target.checked || undefined });
              }}
            />
            Running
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
            <TableHead>Duration</TableHead>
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
                    ? "Could not read the server's tasks."
                    : `${filtered ? "No matching tasks. " : "No tasks. "}PBS shows only this token's own tasks and its jobs unless it holds Sys.Audit on /system/tasks.`}
              </TableCell>
            </TableRow>
          )}
          {tasks.map((task) => {
            const outcome = pbsTaskOutcome(task);
            const isExpanded = expanded.has(task.upid);
            const worker = pbsWorkerId(task.upid);

            return (
              <Fragment key={task.upid}>
                <TableRow
                  className="cursor-pointer"
                  onClick={() => {
                    toggleExpand(task.upid);
                  }}
                >
                  <TableCell className="pr-0 text-muted-foreground">
                    {isExpanded ? (
                      <ChevronDown className="h-4 w-4" />
                    ) : (
                      <ChevronRight className="h-4 w-4" />
                    )}
                  </TableCell>
                  <TableCell className="font-mono text-[12.5px]">
                    <span className="font-medium">{task.worker_type}</span>
                    {worker !== "" && (
                      <span className="ml-2 text-muted-foreground">
                        {worker}
                      </span>
                    )}
                  </TableCell>
                  <TableCell>{task.user}</TableCell>
                  <TableCell className="max-w-[20rem]">
                    {outcome === "running" && (
                      <StateText tone="running">Running</StateText>
                    )}
                    {outcome === "ok" && <StateText tone="ok">OK</StateText>}
                    {outcome === "warning" && (
                      <StateText tone="warn" title={task.status}>
                        {task.status}
                      </StateText>
                    )}
                    {outcome === "failed" && (
                      <StateText tone="bad" title={task.status}>
                        {task.status}
                      </StateText>
                    )}
                    {outcome === "unknown" && (
                      <span className="text-muted-foreground">Unknown</span>
                    )}
                  </TableCell>
                  <TableCell className="whitespace-nowrap">
                    {formatTime(task.starttime)}
                  </TableCell>
                  <TableCell className="whitespace-nowrap tabular-nums">
                    {formatDuration(task.starttime, task.endtime)}
                  </TableCell>
                </TableRow>
                {isExpanded && (
                  <ExpandedDetailRow colSpan={6}>
                    <DefGrid>
                      <DetailField label="Process ID" variant="mono">
                        {task.pid}
                      </DetailField>
                      <DetailField label="Started">
                        {formatTime(task.starttime)}
                      </DetailField>
                      <DetailField label="Ended">
                        {task.endtime ? formatTime(task.endtime) : "-"}
                      </DetailField>
                    </DefGrid>
                    <dl className="text-sm">
                      <dt className="text-xs text-muted-foreground">UPID</dt>
                      <dd className="break-all font-mono text-xs">
                        {task.upid}
                      </dd>
                    </dl>
                    <StopTaskButton
                      pbsId={pbsId}
                      canStop={canManage}
                      upid={task.upid}
                      running={outcome === "running"}
                    />
                    <TaskRowLog
                      pbsId={pbsId}
                      upid={task.upid}
                      running={outcome === "running"}
                    />
                  </ExpandedDetailRow>
                )}
              </Fragment>
            );
          })}
        </TableBody>
      </Table>

      {/* PBS gives no page count, only whether more rows exist. */}
      {(start > 0 || hasMore) && (
        <div className="flex items-center justify-between border-t px-[18px] pt-3">
          <span className="text-[12.5px] text-muted-foreground">
            Page {Math.floor(start / PBS_TASK_PAGE_SIZE) + 1}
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
                  start: Math.max(0, start - PBS_TASK_PAGE_SIZE),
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
                setView({ filters, start: start + PBS_TASK_PAGE_SIZE });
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
