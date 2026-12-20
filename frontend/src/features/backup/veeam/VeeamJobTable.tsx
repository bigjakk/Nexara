import { Fragment } from "react";
import { TableBody, TableHeader, TableRow } from "@/components/ui/table";
import { formatBytes } from "@/lib/format";
import { byId } from "@/hooks/useTableSort";
import type { ColumnDef } from "@/hooks/useColumnLayout";
import { useDataTable } from "@/hooks/useDataTable";
import { usePermissions } from "@/hooks/usePermissions";
import { DataTableFrame } from "@/components/DataTableFrame";
import { DataTableHeadRow } from "@/components/DataTableHeadCells";
import { DataTableCells } from "@/components/DataTableCells";
import { DetailField } from "@/components/DetailField";
import { ExpandedDetailRow } from "@/components/ExpandedDetailRow";
import { ResetColumnsButton } from "@/components/ResetColumnsButton";
import { DefGrid, Panel } from "@/components/page/Panel";
import { UsageBar } from "@/components/UsageBar";
import { expandColumn, useExpandedRows } from "@/hooks/useExpandedRows";
import { StateText } from "../components/StateText";
import {
  bottleneckLabel,
  processingRateLabel,
  resultTone,
} from "./veeam-format";
import { VeeamJobActions } from "./VeeamJobActions";
import { VeeamLiveRunRows } from "./VeeamLiveRunRows";
import { ClusterHistoryButton } from "@/features/history/components/ClusterHistoryButton";
import { useCanViewHistory } from "@/features/history/hooks/useCanViewHistory";
import { backupHistories } from "@/features/history/lib/backup-histories";
import { VeeamTaskTable } from "./VeeamTaskTable";
import type { VeeamJob } from "../types/backup";
import { DateTime } from "@/components/DateTime";

interface VeeamJobTableProps {
  jobs: VeeamJob[];
  /** The server these jobs belong to. Job control posts against it. */
  serverId: string;
}

/**
 * "Failed or cancelled", never a bare "Failed".
 *
 * Veeam records a job cancelled through its own API as result "Failed" with
 * isCanceled false and an empty session log, so there is genuinely no way to
 * tell an operator's stop from a real failure. Labelling it "Failed" would be
 * a confident wrong answer.
 */
function resultLabel(result: string): string {
  return result === "Failed" ? "Failed or cancelled" : result;
}

/**
 * Whether the job is running, by the same rule the Status cell paints.
 *
 * job.status trails the inventory pass by minutes, while a run started from
 * Nexara exists as a session immediately — so a job can be running with
 * status still "Stopped". Shared with the sort accessor below: a column that
 * ordered on the raw field would put a visibly-Running job under "Stopped".
 */
function isRunning(job: VeeamJob): boolean {
  return job.status === "Running" || job.running_session_id !== "";
}

/** Epoch ms, so date columns order chronologically rather than by their text. */
function toEpoch(value: string | null): number | null {
  if (value == null || value === "") return null;
  const parsed = new Date(value).getTime();
  return Number.isNaN(parsed) ? null : parsed;
}

type JobSortKey =
  | "expand"
  | "name"
  | "status"
  | "result"
  | "lastRun"
  | "nextRun"
  | "repository"
  | "guests"
  | "actions";

/** What the chevron and action cells need beyond the job row itself. */
interface JobCtx {
  serverId: string;
  expanded: Set<string>;
}

/**
 * Domain order for the two badge columns, not alphabetical.
 *
 * By label, Status ascending gives Disabled, Inactive, Running, Stopped —
 * burying the jobs actually in flight in third place — and Result ascending
 * only happens to put Failed first, which would quietly stop being true the
 * next time a label is reworded. Both cells still show their label; only the
 * ordering is ranked.
 */
const JOB_STATUS_RANK: Record<string, number> = {
  Running: 0,
  Stopped: 1,
  Inactive: 2,
  Disabled: 3,
};

const JOB_RESULT_RANK: Record<string, number> = {
  "Failed or cancelled": 0,
  Warning: 1,
  Success: 2,
};

/** Each column sorts on what its cell SHOWS, not on the underlying field. */
const COLUMNS: ColumnDef<VeeamJob, JobSortKey, JobCtx>[] = [
  expandColumn("expand"),
  {
    key: "name",
    label: "Job",
    width: 220,
    sortValue: (job) => job.name,
    cell: (job) => <span className="font-medium">{job.name}</span>,
  },
  {
    key: "status",
    label: "Status",
    width: 170,
    sortValue: (job) => {
      if (isRunning(job)) return JOB_STATUS_RANK["Running"] ?? 0;
      if (job.status === "") return null;
      return JOB_STATUS_RANK[job.status] ?? 99;
    },
    cell: (job) => {
      // Whether progress_percent describes THIS run. It is written by the same
      // pass that writes status, so it is only trustworthy when status agrees
      // a run is in flight.
      const measured = job.status === "Running";
      if (!isRunning(job)) {
        return job.status === "Disabled" ? (
          <StateText tone="idle">Disabled</StateText>
        ) : (
          <span className="text-muted-foreground">{job.status || "-"}</span>
        );
      }
      return (
        <div className="flex items-center gap-2.5">
          <StateText tone="running">Running</StateText>
          {/* The bar renders ONLY when Veeam itself reports the job as
              running, because progress_percent is refreshed by the same
              inventory pass that sets status. For a run derived from a live
              session that number is the PREVIOUS run's — normally 100 — so
              drawing it would show a backup that started seconds ago as
              finished. The word with no bar says "running, progress not
              measured yet", which is the truth. */}
          {measured && (
            <div data-testid="job-progress" className="w-16 shrink-0">
              <UsageBar percent={job.progress_percent} progress />
            </div>
          )}
        </div>
      );
    },
  },
  {
    key: "result",
    label: "Last result",
    width: 160,
    sortValue: (job) =>
      job.last_result === ""
        ? null
        : (JOB_RESULT_RANK[resultLabel(job.last_result)] ?? 99),
    cell: (job) =>
      job.last_result === "" ? (
        <span className="text-muted-foreground">-</span>
      ) : (
        <StateText tone={resultTone(job.last_result)}>
          {resultLabel(job.last_result)}
        </StateText>
      ),
  },
  {
    key: "lastRun",
    label: "Last run",
    width: 170,
    sortValue: (job) => toEpoch(job.last_run),
    cell: (job) => <DateTime value={job.last_run} fallback="Never" compact />,
  },
  {
    key: "nextRun",
    label: "Next run",
    width: 170,
    sortValue: (job) => toEpoch(job.next_run),
    cell: (job) => <DateTime value={job.next_run} fallback="Never" compact />,
  },
  {
    key: "repository",
    label: "Repository",
    width: 150,
    sortValue: (job) => job.repository_name || null,
    cell: (job) => job.repository_name || "-",
  },
  {
    key: "guests",
    label: "Guests",
    width: 80,
    align: "right",
    // Counted by Nexara from the last finished run: Veeam's objects_count
    // is what the job includes, so a job on a resource pool reads 1.
    sortValue: (job) => job.guests_count,
    cell: (job) => job.guests_count ?? "-",
  },
  {
    key: "actions",
    label: "Actions",
    width: 180,
    align: "right",
    fixed: true,
    // The action components render their mutation errors and notices inline
    // beside the buttons; truncating this cell would clip the only feedback a
    // failed start/stop ever gives.
    wrap: true,
    cell: (job, ctx) => (
      <div className="flex items-center justify-end gap-1">
        <ClusterHistoryButton
          history={backupHistories.veeamJob(ctx.serverId, job.veeam_id)}
          title={job.name}
          rowsAbove={(colSpan, _entries, since) => (
            <VeeamLiveRunRows
              serverId={ctx.serverId}
              jobId={job.veeam_id}
              since={since}
              colSpan={colSpan}
            />
          )}
        />
        <VeeamJobActions serverId={ctx.serverId} job={job} />
      </div>
    ),
  },
];

/** For a caller who may neither open a job's History nor control it. */
const COLUMNS_NO_ACTIONS = COLUMNS.filter((c) => c.key !== "actions");

export function VeeamJobTable({ jobs, serverId }: VeeamJobTableProps) {
  // The History of a Veeam job is read install-wide on view:veeam
  // (veeamJob); its controls take execute:veeam.
  const canHistory = useCanViewHistory("veeam", true);
  const { canExecute } = usePermissions();
  const anyRowAction = canHistory || canExecute("veeam");
  const {
    layout,
    rows: sortedJobs,
    toggle: toggleSort,
    directionFor,
  } = useDataTable(
    "veeam-jobs",
    anyRowAction ? COLUMNS : COLUMNS_NO_ACTIONS,
    jobs,
    byId,
  );

  const { expanded, toggle: toggleExpand } = useExpandedRows(serverId);

  if (jobs.length === 0) {
    return (
      <Panel>
        <p className="py-6 text-center text-sm text-muted-foreground">
          No Proxmox backup jobs found on this server.
        </p>
      </Panel>
    );
  }

  const cellCtx: JobCtx = { serverId, expanded };

  return (
    <Panel
      flush
      actions={
        layout.isCustomized ? <ResetColumnsButton layout={layout} /> : undefined
      }
    >
      <DataTableFrame layout={layout}>
        <TableHeader>
          <DataTableHeadRow
            layout={layout}
            directionFor={directionFor}
            onSort={toggleSort}
          />
        </TableHeader>
        <TableBody>
          {sortedJobs.map((job) => {
            const isExpanded = expanded.has(job.id);

            return (
              <Fragment key={job.id}>
                <TableRow
                  className="cursor-pointer"
                  onClick={() => {
                    toggleExpand(job.id);
                  }}
                >
                  <DataTableCells row={job} layout={layout} ctx={cellCtx} />
                </TableRow>

                {isExpanded && (
                  <ExpandedDetailRow colSpan={layout.columns.length}>
                    {job.description !== "" && (
                      <p className="text-sm text-muted-foreground">
                        {job.description}
                      </p>
                    )}
                    <DefGrid>
                      <DetailField label="Bottleneck">
                        {bottleneckLabel(job.bottleneck)}
                      </DetailField>
                      <DetailField label="Duration" variant="mono">
                        {job.duration || "—"}
                      </DetailField>
                      <DetailField label="Processing rate" variant="mono">
                        {processingRateLabel(job.processing_rate)}
                      </DetailField>
                      <DetailField label="Schedule">
                        {job.next_run_policy || "—"}
                      </DetailField>
                      <DetailField label="Processed" variant="mono">
                        {formatBytes(job.processed_size)}
                      </DetailField>
                      <DetailField label="Read" variant="mono">
                        {formatBytes(job.read_size)}
                      </DetailField>
                      <DetailField label="Transferred" variant="mono">
                        {formatBytes(job.transferred_size)}
                      </DetailField>
                      <DetailField label="Job type">{job.job_type}</DetailField>
                    </DefGrid>
                    {/* Which guests the job's latest run processed, and
                        which failed — the question a job-level "Failed" raises
                        and cannot answer.

                        The live run when there is one, else the last one Veeam
                        reported. running_session_id is preferred because
                        last_session_id is refreshed by the inventory pass and
                        is stale for a job started since it. */}
                    <VeeamTaskTable
                      serverId={serverId}
                      sessionVeeamId={
                        job.running_session_id || job.last_session_id
                      }
                      enabled={isExpanded}
                      running={job.running_session_id !== ""}
                    />

                    {job.last_result === "Failed" && (
                      <p className="text-xs text-muted-foreground">
                        Veeam records a job stopped through its API the same way
                        it records a genuine failure — same result, no
                        cancellation flag, empty log — so Nexara cannot tell the
                        two apart. Stops made from Nexara are the exception:
                        those are recorded, and the failed-job alert skips them.
                      </p>
                    )}
                  </ExpandedDetailRow>
                )}
              </Fragment>
            );
          })}
        </TableBody>
      </DataTableFrame>
    </Panel>
  );
}
