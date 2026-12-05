import { useTranslation } from "react-i18next";
import {
  Bar,
  BarChart,
  CartesianGrid,
  ResponsiveContainer,
  Tooltip,
  XAxis,
  YAxis,
} from "recharts";

import { Button } from "@/components/ui/button";
import { QueryStateNotice } from "@/components/QueryStateNotice";
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import {
  AXIS_TICK,
  TOOLTIP_STYLE,
} from "@/features/backup/components/chart-style";
import { DATA_COLOR } from "@/lib/chart-colors";
import { formatAxisClock, formatExactDateTime } from "@/lib/format";
import type { HostRef } from "@/lib/host-ref";
import { useAccessLogStats } from "../api/access-log-queries";
import type { AccessLogFilters } from "../lib/access-log-filters";
import type {
  AccessLogCounts,
  AccessLogStatRow,
  AccessLogStatTable,
} from "../types/access-log";

const CLIENT_ERROR_COLOR = "hsl(var(--destructive) / 0.5)";
const SERVER_ERROR_COLOR = "hsl(var(--destructive))";

/** A table's key as a filter, or null for a row that cannot be one. */
type RowFilter = (key: string | undefined) => Partial<AccessLogFilters> | null;

/**
 * The statistics window of the access log (proxmox-widget-toolkit
 * window/AccessLogStats.js): the totals, the requests over time, and the
 * clients, users, path groups and statuses with the most requests. A row sets
 * that value as a filter of the log and closes the window.
 */
export function AccessLogStatsDialog(props: StatsDialogProps) {
  // Mounted only while open, so each opening reads afresh (the read is not kept).
  return props.open ? <StatsDialog {...props} /> : null;
}

interface StatsDialogProps {
  host: HostRef;
  open: boolean;
  /** The log's filters as its route takes them (accessLogParams). */
  filters: URLSearchParams;
  onOpenChange: (open: boolean) => void;
  onFilter: (patch: Partial<AccessLogFilters>) => void;
}

function StatsDialog({
  host,
  open,
  filters,
  onOpenChange,
  onFilter,
}: StatsDialogProps) {
  const { t } = useTranslation("access-log");
  const query = useAccessLogStats(host, filters, open);
  const stats = query.data;
  const pick = (patch: Partial<AccessLogFilters> | null) => {
    if (patch === null) return;
    onFilter(patch);
    onOpenChange(false);
  };
  const tables: [string, AccessLogStatTable | undefined, RowFilter][] = stats
    ? [
        [
          t("stats.clients"),
          stats.clients,
          (key) => (key ? { client: key } : null),
        ],
        [
          t("stats.users"),
          stats["auth-ids"],
          // "-" is Proxmox's exact filter for the requests without a user.
          (key) => ({ authId: key ?? "-", authIdExact: true }),
        ],
        [
          t("stats.pathGroups"),
          stats["path-groups"],
          (key) => (key ? { pathGroup: key } : null),
        ],
        [
          t("stats.statuses"),
          stats.statuses,
          (key) => (key ? { status: key } : null),
        ],
        ...(stats["user-agents"]
          ? ([
              [t("stats.userAgents"), stats["user-agents"], () => null],
            ] satisfies [string, AccessLogStatTable, RowFilter][])
          : []),
      ]
    : [];
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-5xl">
        <DialogHeader>
          <Button
            variant="outline"
            size="sm"
            className="mr-8 h-7 self-start"
            disabled={query.isFetching}
            onClick={() => {
              void query.refetch();
            }}
          >
            {t("stats.reload")}
          </Button>
          <DialogTitle>
            {stats
              ? t("stats.title", {
                  from: formatExactDateTime(stats.since * 1000),
                  to: formatExactDateTime(stats.until * 1000),
                })
              : t("stats.titlePlain")}
          </DialogTitle>
        </DialogHeader>
        {stats ? (
          <div className="max-h-[70vh] space-y-5 overflow-auto">
            <p className="text-sm">
              {t("stats.summary", {
                requests: stats.total.requests,
                clientErrors: stats.total["client-errors"],
                serverErrors: stats.total["server-errors"],
              })}
            </p>
            {(!stats.complete || stats.stopped) && (
              <p className="text-xs text-amber-600 dark:text-amber-400">
                {t("stats.partial")}
              </p>
            )}
            <Histogram stats={stats} />
            <div className="grid gap-5 lg:grid-cols-2">
              {tables.map(([title, table, rowFilter]) => (
                <StatTable
                  key={title}
                  title={title}
                  table={table}
                  rowFilter={rowFilter}
                  onPick={pick}
                />
              ))}
            </div>
          </div>
        ) : (
          <QueryStateNotice
            query={query}
            subject={t("stats.subject")}
            empty={t("empty")}
            skeletonClassName="h-64 w-full"
          />
        )}
      </DialogContent>
    </Dialog>
  );
}

function Histogram({
  stats,
}: {
  stats: NonNullable<ReturnType<typeof useAccessLogStats>["data"]>;
}) {
  const { t } = useTranslation("access-log");
  const { bucket, start } = stats.histogram;
  const data = (stats.histogram.counts ?? []).map((c, i) => ({
    time: formatAxisClock((start + i * bucket) * 1000),
    ok: Math.max(c.requests - c["client-errors"] - c["server-errors"], 0),
    clientErrors: c["client-errors"],
    serverErrors: c["server-errors"],
  }));
  if (data.length === 0) return null;
  return (
    <div className="min-w-0">
      <p className="pb-2 text-xs font-medium text-muted-foreground">
        {t("stats.perBucket", { seconds: bucket })}
      </p>
      <div className="h-44">
        <ResponsiveContainer width="100%" height="100%">
          <BarChart
            data={data}
            margin={{ top: 4, right: 8, bottom: 0, left: 0 }}
          >
            <CartesianGrid
              strokeDasharray="3 4"
              className="stroke-border"
              vertical={false}
            />
            <XAxis
              dataKey="time"
              tick={AXIS_TICK}
              axisLine={false}
              tickLine={false}
              minTickGap={32}
            />
            <YAxis
              tick={AXIS_TICK}
              axisLine={false}
              tickLine={false}
              allowDecimals={false}
              width={36}
            />
            <Tooltip contentStyle={TOOLTIP_STYLE} />
            <Bar
              dataKey="ok"
              name={t("stats.requests")}
              stackId="r"
              fill={DATA_COLOR}
              isAnimationActive={false}
            />
            <Bar
              dataKey="clientErrors"
              name={t("stats.clientErrors")}
              stackId="r"
              fill={CLIENT_ERROR_COLOR}
              isAnimationActive={false}
            />
            <Bar
              dataKey="serverErrors"
              name={t("stats.serverErrors")}
              stackId="r"
              fill={SERVER_ERROR_COLOR}
              isAnimationActive={false}
            />
          </BarChart>
        </ResponsiveContainer>
      </div>
    </div>
  );
}

function StatTable({
  title,
  table,
  rowFilter,
  onPick,
}: {
  title: string;
  table: AccessLogStatTable | undefined;
  rowFilter: RowFilter;
  onPick: (patch: Partial<AccessLogFilters> | null) => void;
}) {
  const { t } = useTranslation("access-log");
  if (!table) return null;
  const counts = (c: AccessLogCounts) => (
    <>
      <TableCell className="text-right">{c.requests}</TableCell>
      <TableCell className="text-right">{c["client-errors"]}</TableCell>
      <TableCell className="text-right">{c["server-errors"]}</TableCell>
    </>
  );
  const rows: AccessLogStatRow[] = table.rows ?? [];
  return (
    <div className="min-w-0">
      <p className="pb-1 text-sm font-medium">{title}</p>
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>{title}</TableHead>
            <TableHead className="text-right">{t("stats.requests")}</TableHead>
            <TableHead className="text-right">
              {t("stats.clientErrors")}
            </TableHead>
            <TableHead className="text-right">
              {t("stats.serverErrors")}
            </TableHead>
            <TableHead>{t("stats.lastSeen")}</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {rows.map((r) => {
            const patch = rowFilter(r.key);
            return (
              <TableRow
                key={r.key ?? "\u0000"}
                className={patch ? "cursor-pointer" : undefined}
                onClick={
                  patch
                    ? () => {
                        onPick(patch);
                      }
                    : undefined
                }
              >
                <TableCell className="max-w-[16rem] break-all">
                  {r.key ?? t("fields.unknown")}
                </TableCell>
                {counts(r)}
                <TableCell className="whitespace-nowrap">
                  {formatExactDateTime(r.last * 1000)}
                </TableCell>
              </TableRow>
            );
          })}
          {table.others.requests > 0 && (
            <TableRow>
              <TableCell className="text-muted-foreground">
                {t("stats.others")}
              </TableCell>
              {counts(table.others)}
              <TableCell />
            </TableRow>
          )}
        </TableBody>
      </Table>
    </div>
  );
}
