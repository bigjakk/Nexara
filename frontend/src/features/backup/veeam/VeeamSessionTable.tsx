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
import { expandColumn, useExpandedRows } from "@/hooks/useExpandedRows";
import { StateText } from "../components/StateText";
import { veeamDurationSeconds } from "./veeam-duration";
import {
  bottleneckLabel,
  processingRateLabel,
  resultTone,
  sessionResultLabel,
} from "./veeam-format";
import { VeeamSessionActions } from "./VeeamSessionActions";
import { ClusterHistoryButton } from "@/features/history/components/ClusterHistoryButton";
import { useCanViewHistory } from "@/features/history/hooks/useCanViewHistory";
import { backupHistories } from "@/features/history/lib/backup-histories";
import { VeeamSessionLog } from "./VeeamSessionLog";
import { VeeamTaskTable } from "./VeeamTaskTable";
import type { VeeamSession } from "../types/backup";
import { DateTime } from "@/components/DateTime";

interface VeeamSessionTableProps {
  sessions: VeeamSession[];
  /** The server these runs belong to. Stopping one posts against it. */
  serverId: string;
}

/** Epoch ms, so date columns order chronologically rather than by their text. */
function toEpoch(value: string | null): number | null {
  if (value == null || value === "") return null;
  const parsed = new Date(value).getTime();
  return Number.isNaN(parsed) ? null : parsed;
}

/**
 * Severity order for the Result column, not alphabetical.
 *
 * Sorting the label ascending gives Failed, Stopped, Success, Warning — which
 * is close to right by accident, and would silently stop being right if a
 * label were reworded. Ranking says it on purpose. The cell still shows the
 * label; only the ordering is domain-ranked.
 */
const SESSION_RESULT_RANK: Record<string, number> = {
  "Failed or cancelled": 0,
  "Stopped from Nexara": 1,
  Warning: 2,
  Success: 3,
};

type SessionSortKey =
  | "expand"
  | "name"
  | "state"
  | "result"
  | "mode"
  | "started"
  | "duration"
  | "transferred"
  | "actions";

/** What the chevron and action cells need beyond the session row itself. */
interface SessionCtx {
  serverId: string;
  expanded: Set<string>;
}

/** Each column sorts on what its cell SHOWS, not on the underlying field. */
const COLUMNS: ColumnDef<VeeamSession, SessionSortKey, SessionCtx>[] = [
  expandColumn("expand"),
  {
    key: "name",
    label: "Job",
    width: 220,
    sortValue: (session) => session.name,
    cell: (session) => <span className="font-medium">{session.name}</span>,
  },
  {
    key: "state",
    label: "State",
    width: 130,
    sortValue: (session) => session.state || null,
    // "Stopped" is how every finished run reads, so it is left plain; a run
    // still in any other state is in flight, by the rule its Stop button and
    // its guest list follow.
    cell: (session) =>
      session.state === "" || session.state === "Stopped" ? (
        <span className="text-muted-foreground">{session.state || "-"}</span>
      ) : (
        <StateText tone="running">{session.state}</StateText>
      ),
  },
  {
    key: "result",
    label: "Result",
    width: 180,
    sortValue: (session) => {
      const label = sessionResultLabel(session);
      return label === null ? null : (SESSION_RESULT_RANK[label] ?? 99);
    },
    cell: (session) => {
      // Never a bare "Failed": Veeam records an API-cancelled run identically
      // to a real failure. Keyed on nexara_STOPPED, not nexara_initiated — a
      // run Nexara STARTED can fail for a completely real reason, and
      // labelling that "stopped" would tell an operator to ignore a genuine
      // backup failure. A null label is the resultless run, which is the same
      // question the sort above asks.
      const label = sessionResultLabel(session);
      if (label === null) {
        return <span className="text-muted-foreground">—</span>;
      }
      return <StateText tone={resultTone(session.result)}>{label}</StateText>;
    },
  },
  {
    key: "mode",
    label: "Mode",
    width: 110,
    sortValue: (session) => session.algorithm || null,
    cell: (session) => session.algorithm || "—",
  },
  {
    key: "started",
    label: "Started",
    width: 170,
    sortValue: (session) => toEpoch(session.creation_time),
    cell: (session) => <DateTime value={session.creation_time} compact />,
  },
  {
    key: "duration",
    label: "Duration",
    width: 100,
    // veeamDurationSeconds already answers null for anything it cannot parse,
    // the empty string included.
    sortValue: (session) => veeamDurationSeconds(session.duration),
    cell: (session) => (
      <span className="tabular-nums">{session.duration || "—"}</span>
    ),
  },
  {
    key: "transferred",
    label: "Transferred",
    width: 120,
    align: "right",
    sortValue: (session) => session.transferred_size,
    cell: (session) => (
      <span className="tabular-nums">
        {formatBytes(session.transferred_size)}
      </span>
    ),
  },
  {
    key: "actions",
    label: "Actions",
    width: 160,
    align: "right",
    fixed: true,
    // The action components render their mutation errors and notices inline
    // beside the buttons; truncating this cell would clip the only feedback a
    // failed start/stop ever gives.
    wrap: true,
    cell: (session, ctx) => (
      <div className="flex items-center justify-end gap-1">
        <ClusterHistoryButton
          history={backupHistories.veeamSession(ctx.serverId, session.veeam_id)}
          title={session.name}
        />
        <VeeamSessionActions serverId={ctx.serverId} session={session} />
      </div>
    ),
  },
];

/** For a caller who may neither open a run's History nor control it. */
const COLUMNS_NO_ACTIONS = COLUMNS.filter((c) => c.key !== "actions");

export function VeeamSessionTable({
  sessions,
  serverId,
}: VeeamSessionTableProps) {
  // The History of a Veeam run is read install-wide on view:veeam
  // (veeamSession); its controls take execute:veeam.
  const canHistory = useCanViewHistory("veeam", true);
  const { canExecute } = usePermissions();
  const anyRowAction = canHistory || canExecute("veeam");
  const {
    layout,
    rows: sortedSessions,
    toggle: toggleSort,
    directionFor,
  } = useDataTable(
    "veeam-sessions",
    anyRowAction ? COLUMNS : COLUMNS_NO_ACTIONS,
    sessions,
    byId,
  );

  const { expanded, toggle: toggleExpand } = useExpandedRows(serverId);

  if (sessions.length === 0) {
    return (
      <Panel>
        <p className="py-6 text-center text-sm text-muted-foreground">
          No Proxmox backup runs recorded yet.
        </p>
      </Panel>
    );
  }

  const cellCtx: SessionCtx = { serverId, expanded };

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
          {sortedSessions.map((session) => {
            const isExpanded = expanded.has(session.id);

            return (
              <Fragment key={session.id}>
                <TableRow
                  className="cursor-pointer"
                  onClick={() => {
                    toggleExpand(session.id);
                  }}
                >
                  <DataTableCells row={session} layout={layout} ctx={cellCtx} />
                </TableRow>

                {isExpanded && (
                  <ExpandedDetailRow colSpan={layout.columns.length}>
                    <DefGrid>
                      <DetailField label="Finished">
                        <DateTime value={session.end_time} />
                      </DetailField>
                      <DetailField label="Bottleneck">
                        {bottleneckLabel(session.bottleneck)}
                      </DetailField>
                      <DetailField label="Processing rate" variant="mono">
                        {processingRateLabel(session.processing_rate)}
                      </DetailField>
                      <DetailField label="Initiated by">
                        {session.initiated_by || "—"}
                      </DetailField>
                      <DetailField label="Processed" variant="mono">
                        {formatBytes(session.processed_size)}
                      </DetailField>
                      <DetailField label="Read" variant="mono">
                        {formatBytes(session.read_size)}
                      </DetailField>
                    </DefGrid>

                    {session.result_message !== "" &&
                      session.result_message !== "Success" && (
                        <p className="text-sm text-muted-foreground">
                          {session.result_message}
                        </p>
                      )}

                    {session.result === "Failed" && !session.nexara_stopped && (
                      <p className="text-xs text-muted-foreground">
                        Veeam records a run stopped through its API the same way
                        it records a genuine failure, with no cancellation flag
                        and an empty log — so this may have been someone
                        stopping the job from the Veeam console.
                      </p>
                    )}

                    {/* Which guests this run processed, and which failed.
                        The run's own result cannot say — "Failed" on a job
                        covering eleven guests names none of them. */}
                    <VeeamTaskTable
                      serverId={serverId}
                      sessionVeeamId={session.veeam_id}
                      enabled={isExpanded}
                      // An empty state is FINISHED, not running —
                      // matching VeeamSessionActions, which reads the
                      // same field and already treats it that way.
                      // Without the first clause a malformed row tells
                      // the operator to wait for detail on a run that is
                      // not going anywhere.
                      running={
                        session.state !== "" && session.state !== "Stopped"
                      }
                    />

                    {/* Fetched only once the row is open: each read costs a
                        fresh logon against the Veeam server. */}
                    <VeeamSessionLog
                      serverId={serverId}
                      session={session}
                      enabled={isExpanded}
                    />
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
