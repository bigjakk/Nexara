import { Fragment, useState } from "react";
import { useTranslation } from "react-i18next";
import { TableBody, TableHeader, TableRow } from "@/components/ui/table";
import { Button } from "@/components/ui/button";
import { Pencil, PlugZap, Trash2 } from "lucide-react";
import { byId } from "@/hooks/useTableSort";
import type { ColumnDef } from "@/hooks/useColumnLayout";
import { useDataTable } from "@/hooks/useDataTable";
import { DataTableFrame } from "@/components/DataTableFrame";
import { DataTableHeadRow } from "@/components/DataTableHeadCells";
import { DataTableCells } from "@/components/DataTableCells";
import { DetailField } from "@/components/DetailField";
import { ExpandedDetailRow } from "@/components/ExpandedDetailRow";
import { ResetColumnsButton } from "@/components/ResetColumnsButton";
import { DefGrid, Panel } from "@/components/page/Panel";
import { expandColumn, useExpandedRows } from "@/hooks/useExpandedRows";
import { ClusterHistoryButton } from "@/features/history/components/ClusterHistoryButton";
import { useCanViewHistory } from "@/features/history/hooks/useCanViewHistory";
import { backupHistories } from "@/features/history/lib/backup-histories";
import { useTestVeeamServer } from "../api/backup-queries";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { usePermissions } from "@/hooks/usePermissions";
import { describeError } from "@/lib/api-error";
import type { VeeamProbeResult, VeeamServer } from "../types/backup";
import { VeeamProbeSummary } from "./VeeamProbeSummary";
import { VeeamServerStatusBadge } from "./VeeamServerStatusBadge";
import {
  veeamServerStatus,
  type VeeamServerStatus,
} from "./veeam-server-status";
import { DateTime } from "@/components/DateTime";

interface VeeamServerTableProps {
  servers: VeeamServer[];
  onEdit: (server: VeeamServer) => void;
  onDelete: (server: VeeamServer) => void;
}

type ServerSortKey =
  | "expand"
  | "name"
  | "address"
  | "version"
  | "edition"
  | "status"
  | "actions";

/** What the chevron and action cells need beyond the server row itself. */
interface ServerCtx {
  expanded: Set<string>;
  /** Where a row's connection test reports back to. The button owns the
   *  request; the table owns the per-server maps the expanded row reads. */
  onTestStart: (id: string) => void;
  onTestResult: (id: string, result: VeeamProbeResult) => void;
  onTestError: (id: string, message: string) => void;
  onEdit: (server: VeeamServer) => void;
  onDelete: (server: VeeamServer) => void;
  /** Test and Edit take manage:veeam install-wide, Delete delete:veeam. */
  canManage: boolean;
  canDelete: boolean;
}

/**
 * One row's Test button, with its own mutation instance.
 *
 * Per row, not per table, and that is the whole point. A MutationObserver
 * tracks exactly one mutation: `mutate()` overwrites the callbacks it was last
 * given and detaches the observer from the previous mutation before starting
 * the new one. Shared across rows, that meant testing server A and then server
 * B before A answered silently threw A's result away — A's `onSuccess` never
 * ran, nothing was written under its id, and its row never opened, so the
 * operator saw the button do nothing at all. It also reported only the most
 * recent server as pending, re-enabling A's button mid-flight.
 *
 * An observer each keeps both facts per row: A's callbacks survive B starting,
 * and each button disables only for its own request.
 */
function VeeamServerTestButton({
  server,
  onStart,
  onResult,
  onError,
}: {
  server: VeeamServer;
  onStart: (id: string) => void;
  onResult: (id: string, result: VeeamProbeResult) => void;
  onError: (id: string, message: string) => void;
}) {
  const { t } = useTranslation("backup");
  const testServer = useTestVeeamServer();
  // The row shows its test's failure (the hook opts out of the app's toast);
  // one that lands after the row has gone is toasted instead.
  const settle = useSaveOutcome();

  return (
    <Button
      variant="ghost"
      size="sm"
      title="Test connection"
      disabled={testServer.isPending}
      onClick={() => {
        onStart(server.id);
        settle(testServer.mutateAsync(server.id), {
          action: t("veeamServerTestAction", { name: server.name }),
          onSuccess: (result) => {
            onResult(server.id, result);
          },
          onError: (err) => {
            onError(server.id, describeError(err) || "Connection test failed");
          },
        });
      }}
    >
      <PlugZap className="h-4 w-4" />
    </Button>
  );
}

/**
 * Severity order for the Status column, not alphabetical.
 *
 * Sorted by label, ascending gives Connected, Disabled, Error, Syncing — so
 * the first click on Status buries the broken servers at the bottom, which is
 * the opposite of why anyone clicks it. The cell still shows the badge's
 * label; only the ordering is ranked.
 */
const STATUS_RANK: Record<VeeamServerStatus, number> = {
  Error: 0,
  Disabled: 1,
  Syncing: 2,
  Connected: 3,
};

/** Each column sorts on what its cell SHOWS, not on the underlying field. */
const COLUMNS: ColumnDef<VeeamServer, ServerSortKey, ServerCtx>[] = [
  expandColumn("expand"),
  {
    key: "name",
    label: "Name",
    width: 180,
    sortValue: (server) => server.name,
    cell: (server) => <span className="font-medium">{server.name}</span>,
  },
  {
    key: "address",
    label: "Address",
    width: 260,
    sortValue: (server) => server.base_url,
    // A Veeam base URL is an FQDN with a port; clipping it hides which host a
    // row is even about.
    wrap: true,
    cell: (server) => (
      <span className="break-all font-mono text-[12.5px] text-muted-foreground">
        {server.base_url}
      </span>
    ),
  },
  {
    key: "version",
    label: "Version",
    width: 140,
    sortValue: (server) => server.product_version || null,
    cell: (server) => (
      <span className="tabular-nums">{server.product_version || "-"}</span>
    ),
  },
  {
    key: "edition",
    label: "Edition",
    width: 150,
    sortValue: (server) => server.license_edition || null,
    cell: (server) =>
      server.license_edition === "" ? (
        <span className="text-muted-foreground">-</span>
      ) : (
        server.license_edition
      ),
  },
  {
    key: "status",
    label: "Status",
    width: 130,
    sortValue: (server) => STATUS_RANK[veeamServerStatus(server)],
    cell: (server) => <VeeamServerStatusBadge server={server} plain />,
  },
  {
    key: "actions",
    label: "Actions",
    width: 180,
    align: "right",
    fixed: true,
    // The row toggles expansion on click, so the buttons stop the event
    // themselves — otherwise testing a connection would also expand the row.
    cell: (server, ctx) => (
      <div
        onClick={(e) => {
          e.stopPropagation();
        }}
      >
        <ClusterHistoryButton
          history={backupHistories.veeamServer(server.id)}
          title={server.name}
        />
        {ctx.canManage && (
          <>
            <VeeamServerTestButton
              server={server}
              onStart={ctx.onTestStart}
              onResult={ctx.onTestResult}
              onError={ctx.onTestError}
            />
            <Button
              variant="ghost"
              size="sm"
              title="Edit"
              onClick={() => {
                ctx.onEdit(server);
              }}
            >
              <Pencil className="h-4 w-4" />
            </Button>
          </>
        )}
        {ctx.canDelete && (
          <Button
            variant="ghost"
            size="sm"
            title="Delete"
            onClick={() => {
              ctx.onDelete(server);
            }}
          >
            <Trash2 className="h-4 w-4" />
          </Button>
        )}
      </div>
    ),
  },
];

/** For a caller who may neither open a server's History nor change it. */
const COLUMNS_NO_ACTIONS = COLUMNS.filter((c) => c.key !== "actions");

export function VeeamServerTable({
  servers,
  onEdit,
  onDelete,
}: VeeamServerTableProps) {
  const { hasGlobalPermission } = usePermissions();
  const canManage = hasGlobalPermission("manage", "veeam");
  const canDelete = hasGlobalPermission("delete", "veeam");
  // The History of a Veeam server is read install-wide on view:veeam.
  const canHistory = useCanViewHistory("veeam", true);
  const {
    layout,
    rows: sortedServers,
    toggle: toggleSort,
    directionFor,
  } = useDataTable(
    "veeam-servers",
    canHistory || canManage || canDelete ? COLUMNS : COLUMNS_NO_ACTIONS,
    servers,
    byId,
  );

  const { expanded, toggle: toggleExpand, expand } = useExpandedRows();
  // Per-server test results, keyed by id: one server's probe must not clear
  // another's, and a shared mutation result would do exactly that.
  const [probes, setProbes] = useState<Record<string, VeeamProbeResult>>({});
  const [probeErrors, setProbeErrors] = useState<Record<string, string>>({});

  const cellCtx: ServerCtx = {
    expanded,
    onTestStart: handleTestStart,
    onTestResult: handleTestResult,
    onTestError: handleTestError,
    onEdit,
    onDelete,
    canManage,
    canDelete,
  };

  /**
   * Drop any error from a previous attempt on this server, without disturbing
   * the others.
   *
   * This is also what disables the Test button in the click's own commit. The
   * mutation is already pending when `mutate()` returns, but query-core
   * notifies its listeners through a setTimeout(0); this setState is the only
   * render in the same tick, and it is what lets the button's
   * useSyncExternalStore re-read that already-pending snapshot. Always
   * returning a fresh object is therefore load-bearing — bailing out with
   * `prev` when there is no error to clear would defer the disable by a
   * macrotask, and a fast double-click would fire two probes.
   */
  function handleTestStart(id: string) {
    setProbeErrors((prev) =>
      Object.fromEntries(Object.entries(prev).filter(([key]) => key !== id)),
    );
  }

  function handleTestResult(id: string, result: VeeamProbeResult) {
    setProbes((prev) => ({ ...prev, [id]: result }));
    // Show the answer without making the operator hunt for it.
    expand(id);
  }

  function handleTestError(id: string, message: string) {
    setProbeErrors((prev) => ({ ...prev, [id]: message }));
    expand(id);
  }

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
          {sortedServers.map((server) => {
            const isExpanded = expanded.has(server.id);
            const probe = probes[server.id];
            const probeError = probeErrors[server.id];

            return (
              <Fragment key={server.id}>
                <TableRow
                  className="cursor-pointer"
                  onClick={() => {
                    toggleExpand(server.id);
                  }}
                >
                  <DataTableCells row={server} layout={layout} ctx={cellCtx} />
                </TableRow>

                {isExpanded && (
                  <ExpandedDetailRow
                    colSpan={layout.columns.length}
                    spacing="space-y-4"
                  >
                    <DefGrid>
                      {/* Withheld from read-only callers: it is half of a
                          domain administrator credential. */}
                      <DetailField
                        label="Username"
                        variant={server.username === "" ? "muted" : "mono"}
                      >
                        {server.username === ""
                          ? "Hidden: requires manage:veeam"
                          : server.username}
                      </DetailField>
                      <DetailField label="API revision" variant="mono">
                        {server.api_revision || "-"}
                      </DetailField>
                      <DetailField label="Certificate">
                        {server.tls_fingerprint !== ""
                          ? "Pinned (SHA-256)"
                          : server.verify_tls
                            ? "Verified against system CAs"
                            : "Not verified"}
                      </DetailField>
                      <DetailField label="Last sync">
                        <DateTime value={server.last_sync_at} fallback="Never" />
                      </DetailField>
                      <DetailField label="Added">
                        <DateTime value={server.created_at} fallback="Never" />
                      </DetailField>
                    </DefGrid>

                    {server.tls_fingerprint !== "" && (
                      <div>
                        <p className="mb-1 text-xs text-muted-foreground">
                          Pinned fingerprint
                        </p>
                        <code className="select-all break-all font-mono text-xs">
                          {server.tls_fingerprint}
                        </code>
                      </div>
                    )}

                    {server.last_sync_error !== "" && (
                      <p className="text-sm text-destructive">
                        Last sync failed: {server.last_sync_error}
                      </p>
                    )}

                    {probeError != null && (
                      <p className="text-sm text-destructive">{probeError}</p>
                    )}

                    {probe != null && probeError == null && (
                      <VeeamProbeSummary probe={probe} />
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
