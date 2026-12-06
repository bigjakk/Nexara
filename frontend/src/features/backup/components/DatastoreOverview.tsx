import { useMemo, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { ScrollText } from "lucide-react";
import { Panel } from "@/components/page/Panel";
import { Button } from "@/components/ui/button";
import { Stat, StatStrip, type StatTone } from "@/components/page/StatStrip";
import { Segmented } from "@/components/ui/segmented";
import { usePBSServerCan } from "@/features/pbs-server/hooks/usePBSServerCan";
import { PBSDatastorePermissionsButton } from "@/features/pbs-server/access/components/PBSDatastorePermissionsButton";
import { ClusterHistoryButton } from "@/features/history/components/ClusterHistoryButton";
import { backupHistories } from "@/features/history/lib/backup-histories";
import { formatBytes, formatDateTime, formatPercent } from "@/lib/format";
import { usageLevel } from "@/lib/usage-level";
import {
  useDatastoreConfig,
  usePBSDatastoreMetrics,
  usePBSSnapshots,
  usePBSVerifyJobs,
} from "../api/backup-queries";
import {
  refreshAfterDatastoreTask,
  usePBSDatastoreCounts,
} from "../api/pbs-datastore-admin-queries";
import { usePBSGCStatus } from "../api/pbs-datastore-queries";
import { backendType, maintenanceLabel } from "../lib/datastore-options";
import {
  FORECAST_HORIZON_DAYS,
  backupGroupFacts,
  capacityForecast,
  estimatedFull,
  lastGarbageCollection,
  snapshotFacts,
  verifyFacts,
  type LastRun,
  type VerifyFacts,
} from "../lib/datastore-facts";
import type { PBSDatastoreStatus } from "../types/backup";
import { CapacityForecastView } from "./CapacityForecastChart";
import { DatastoreChart, DatastoreUsageView } from "./DatastoreChart";
import { AddDatastoreButton } from "./AddDatastoreButton";
import { DatastoreComment } from "./DatastoreComment";
import { DatastoreConfig } from "./DatastoreConfig";
import { DatastoreS3Stats } from "./DatastoreS3Stats";
import { DatastoreIOView } from "./DatastoreIOChart";
import {
  IO_TIMEFRAMES,
  PBS_USAGE_MONTH,
  USAGE_TIMEFRAMES,
  type IOTimeframe,
  type UsageWindow,
} from "./datastore-timeframes";
import { DatastoreHistoryView } from "./DatastoreHistoryChart";
import { GCDialog } from "./GCDialog";
import { MountButtons } from "./MountButtons";
import { PBSTaskDialog } from "./PBSTaskDialog";
import { PruneDialog } from "./PruneDialog";
import { RemoveDatastoreDialog } from "./RemoveDatastoreDialog";
import { S3RefreshButton } from "./S3RefreshButton";

interface DatastoreOverviewProps {
  datastores: PBSDatastoreStatus[];
  /** The server they are on. */
  pbsId: string;
  /** The role may run GC and prune here: manage:backup on the server's scope. */
  canManage: boolean;
}

/**
 * A server's datastores, one panel each: how full it is and what looks after
 * it, its charts, how it is configured. With several, a chart comparing them
 * comes first.
 */
export function DatastoreOverview({
  datastores,
  pbsId,
  canManage,
}: DatastoreOverviewProps) {
  const queryClient = useQueryClient();
  const can = usePBSServerCan(pbsId);
  // The task an add or a remove started. Its window is held here, above both the
  // Add button (which moves when the first datastore appears) and the panel of a
  // datastore being removed (which goes), so neither takes it down.
  const [task, setTask] = useState<{ upid: string; title: string } | null>(
    null,
  );
  const follow = (upid: string, title: string) => {
    setTask({ upid, title });
  };

  return (
    <div className="space-y-4">
      <div className="flex justify-end empty:hidden">
        <AddDatastoreButton pbsId={pbsId} onStarted={follow} />
      </div>
      {datastores.length === 0 && (
        <Panel>
          <p className="text-sm text-muted-foreground">No datastores found.</p>
        </Panel>
      )}
      {datastores.length > 1 && <DatastoreChart pbsId={pbsId} />}
      {datastores.map((ds) => (
        <DatastorePanel
          key={ds.store}
          pbsId={pbsId}
          datastore={ds}
          canManage={canManage}
          onTask={follow}
        />
      ))}
      <PBSTaskDialog
        pbsId={pbsId}
        upid={task?.upid ?? null}
        title={task?.title ?? ""}
        canStop={can.server("manage", "backup")}
        onClose={() => {
          setTask(null);
          refreshAfterDatastoreTask(queryClient, pbsId);
        }}
      />
    </div>
  );
}

/** Which chart the panel is drawing. */
type DatastoreView = "usage" | "forecast" | "io";

const VIEW_OPTIONS = [
  { value: "usage", label: "Usage" },
  { value: "forecast", label: "Forecast" },
  { value: "io", label: "I/O" },
] as const;

function ago(unixSeconds: number): string {
  return formatDateTime(unixSeconds * 1000, "—", "relative");
}

function gcSub(last: LastRun | null): string | undefined {
  if (last === null) return undefined;
  switch (last.outcome) {
    case "running":
      return "Running now";
    case "ok":
      return `Last run OK ${ago(last.at)}`;
    case "warning":
      return `Last run had warnings ${ago(last.at)}`;
    case "failed":
      return `Last run failed ${ago(last.at)}`;
    case "unknown":
      return `Last result unknown ${ago(last.at)}`;
  }
}

function verifySub(facts: VerifyFacts, verifyNew: boolean): string {
  if (facts.jobs === 0) {
    return verifyNew ? "New backups are verified" : "No verify job";
  }
  const jobs = facts.jobs > 1 ? `${String(facts.jobs)} jobs. ` : "";
  switch (facts.tone) {
    case "ok":
      return `${jobs}Last run OK`;
    case "warn":
      return `${jobs}Last run had warnings`;
    case "bad":
      return `${jobs}Last run failed`;
    case "unknown":
      return `${jobs}Last result unknown`;
    case "idle":
      return `${jobs}No result yet`;
  }
}

function DatastorePanel({
  pbsId,
  datastore: ds,
  canManage,
  onTask,
}: {
  pbsId: string;
  datastore: PBSDatastoreStatus;
  canManage: boolean;
  onTask: (upid: string, title: string) => void;
}) {
  const { t } = useTranslation("backup");
  const [view, setView] = useState<DatastoreView>("usage");
  const [usageWindow, setUsageWindow] = useState<UsageWindow>("24h");
  const [ioWindow, setIoWindow] = useState<IOTimeframe>("hour");
  const [gcLog, setGcLog] = useState<string | null>(null);

  // The lists the page reads for its tabs, shared through the query cache.
  const { data: snapshots } = usePBSSnapshots(pbsId);
  const { data: verifyJobs } = usePBSVerifyJobs(pbsId);
  const { data: config } = useDatastoreConfig(pbsId, ds.store);
  // PBS names the backend in the usage list from 4.1.6; its configuration has
  // had it since the backend did, as PBS's own interface reads it.
  const isS3 =
    ds["backend-type"] === "s3" || backendType(config?.backend) === "s3";
  const { data: gc } = usePBSGCStatus(pbsId, ds.store);
  const { data: counted } = usePBSDatastoreCounts(pbsId, ds.store);
  const groups = counted?.counts ? backupGroupFacts(counted.counts) : null;
  const week = usePBSDatastoreMetrics(pbsId, "7d");
  const usageWeek = { isLoading: week.isLoading, isError: week.isError };

  const forecast = useMemo(
    () => capacityForecast(week.data ?? [], ds.store),
    [week.data, ds.store],
  );

  const sized = ds.total !== null && ds.used !== null && ds.avail !== null;
  const usedPct =
    ds.total !== null && ds.used !== null && ds.total > 0
      ? (ds.used / ds.total) * 100
      : null;
  // Why there are no figures, in PBS's words where it gave any.
  const unsizedReason =
    ds["mount-status"] === "notmounted"
      ? "Not mounted"
      : ds.error
        ? ds.error
        : "Size not reported";
  const level = usageLevel(usedPct);
  // PBS's own estimate, from a month of its RRD; Nexara's projection from its
  // week of samples stays in the Forecast chart.
  const full = estimatedFull(ds, Date.now() / 1000);
  const freeTone: StatTone =
    ds.avail === 0
      ? "bad"
      : full.inSeconds !== null &&
          full.inSeconds <= FORECAST_HORIZON_DAYS * 86_400
        ? "warn"
        : "default";
  // Chunks a verify marked bad that garbage collection still keeps.
  const stillBad = ds["gc-status"]?.["still-bad"] ?? 0;
  const snaps = snapshotFacts(snapshots ?? [], ds.store);
  const lastGC = gc === undefined ? null : lastGarbageCollection(gc);
  const verify = verifyFacts(verifyJobs ?? [], ds.store);
  const verifyNew = config?.["verify-new"] === true;
  // "Read only: <message>", as PBS words it, not the stored property string.
  const maintenance = maintenanceLabel(config?.["maintenance-mode"]);
  // Not known yet, or not readable: the jobs have not been read, or there are
  // none and the config that could still say "on arrival" has not been either.
  // A dash then, as the figures beside it show, never a confident "None".
  const verifyUnknown =
    verifyJobs === undefined || (verify.jobs === 0 && config === undefined);

  // The status repeats the configured schedule from PBS 3.2; before, only the
  // config has it.
  const gcSchedule = gc?.schedule ?? config?.["gc-schedule"] ?? "";
  const gcTone: StatTone =
    lastGC?.outcome === "failed"
      ? "bad"
      : lastGC?.outcome === "warning"
        ? "warn"
        : gcSchedule === ""
          ? "quiet"
          : "default";
  const verifyTone: StatTone =
    verify.tone === "bad"
      ? "bad"
      : verify.tone === "warn"
        ? "warn"
        : verify.jobs === 0
          ? "quiet"
          : "default";

  return (
    <Panel
      flush
      title={ds.store}
      aside={
        maintenance === null ? undefined : (
          <span className="text-amber-700 dark:text-amber-400">
            {maintenance}
          </span>
        )
      }
      actions={
        <>
          <ClusterHistoryButton
            history={backupHistories.pbsServer(pbsId, ds.store)}
            title={ds.store}
          />
          <PBSDatastorePermissionsButton pbsId={pbsId} store={ds.store} />
          <RemoveDatastoreDialog
            pbsId={pbsId}
            store={ds.store}
            s3={isS3}
            onStarted={onTask}
          />
          {gc?.upid && (
            <Button
              variant="outline"
              size="sm"
              className="gap-1.5"
              onClick={() => {
                setGcLog(gc.upid);
              }}
            >
              <ScrollText className="h-3.5 w-3.5" />
              GC log
            </Button>
          )}
          {canManage && (
            <>
              {isS3 && <S3RefreshButton pbsId={pbsId} store={ds.store} />}
              <MountButtons
                pbsId={pbsId}
                store={ds.store}
                config={config}
                mountStatus={ds["mount-status"]}
                onTask={onTask}
              />
              <GCDialog pbsId={pbsId} store={ds.store} />
              <PruneDialog pbsId={pbsId} store={ds.store} />
            </>
          )}
        </>
      }
    >
      <StatStrip className="pb-4">
        <Stat
          label={isS3 ? "Local Cache Usage" : "Used"}
          value={sized ? formatBytes(ds.used ?? 0) : "—"}
          sub={
            !sized
              ? unsizedReason
              : usedPct === null || ds.total === null
                ? undefined
                : `${formatPercent(usedPct)} of ${formatBytes(ds.total)}`
          }
          percent={usedPct}
          tone={level === "err" ? "bad" : level === "warn" ? "warn" : "default"}
        />
        <Stat
          label="Free"
          value={sized ? formatBytes(ds.avail ?? 0) : "—"}
          sub={sized ? `Estimated full: ${full.text}` : undefined}
          tone={freeTone}
        />
        <Stat
          label="Snapshots"
          value={snapshots === undefined ? "—" : String(snaps.count)}
          sub={
            snaps.count > 0
              ? `${String(snaps.guests)} ${snaps.guests === 1 ? "guest" : "guests"}, ${String(snaps.verified)} verified`
              : undefined
          }
          tone={
            snapshots !== undefined && snaps.count === 0 ? "quiet" : "default"
          }
        />
        <Stat
          label={t("datastoreCounts.groups")}
          value={groups === null ? "—" : String(groups.total)}
          sub={
            groups === null || groups.byType.length === 0
              ? undefined
              : groups.byType
                  .map((c) =>
                    t(`datastoreCounts.type.${c.type}`, { count: c.groups }),
                  )
                  .join(" · ")
          }
          tone={groups !== null && groups.total === 0 ? "quiet" : "default"}
        />
        <Stat
          label="Garbage collection"
          value={
            config === undefined && gc?.schedule === undefined
              ? "—"
              : gcSchedule !== ""
                ? gcSchedule
                : "Manual"
          }
          sub={gcSub(lastGC)}
          tone={gcTone}
        />
        {isS3 && (
          <DatastoreS3Stats
            pbsId={pbsId}
            store={ds.store}
            backend={config?.backend}
          />
        )}
        {stillBad > 0 && (
          <Stat label="Bad chunks" value={String(stillBad)} tone="bad" />
        )}
        <Stat
          label="Verification"
          value={
            verifyUnknown
              ? "—"
              : verify.schedule !== ""
                ? verify.schedule
                : verify.jobs > 0
                  ? "Manual"
                  : verifyNew
                    ? "On arrival"
                    : "None"
          }
          sub={verifyUnknown ? undefined : verifySub(verify, verifyNew)}
          tone={verifyUnknown ? "default" : verifyTone}
        />
      </StatStrip>

      {/* The chart and the configuration side by side, folding to a stack.
          Each wears a rule on its top and left edge, and the clipped
          negative margin hides whichever of them lies on the outside. */}
      <div className="overflow-hidden border-t">
        <div className="-ml-px -mt-px flex flex-wrap">
          <div className="min-w-0 flex-[999_1_460px] border-l border-t px-[18px] pb-2 pt-4">
            <div className="flex flex-wrap items-center gap-2 pb-4">
              <Segmented
                aria-label={`Chart for ${ds.store}`}
                value={view}
                onValueChange={setView}
                options={VIEW_OPTIONS}
              />
              <div className="ml-auto">
                {view === "usage" && (
                  <Segmented
                    aria-label="Time range"
                    value={usageWindow}
                    onValueChange={setUsageWindow}
                    options={[
                      ...USAGE_TIMEFRAMES.map((tf) => ({
                        value: tf,
                        label: tf,
                      })),
                      {
                        value: PBS_USAGE_MONTH,
                        label: t("datastoreCounts.pbsMonth"),
                      },
                    ]}
                  />
                )}
                {view === "io" && (
                  <Segmented
                    aria-label="Time range"
                    value={ioWindow}
                    onValueChange={setIoWindow}
                    options={IO_TIMEFRAMES}
                  />
                )}
              </div>
            </div>
            {view === "usage" && usageWindow === PBS_USAGE_MONTH && (
              <DatastoreHistoryView datastore={ds} s3={isS3} />
            )}
            {view === "usage" && usageWindow !== PBS_USAGE_MONTH && (
              <DatastoreUsageView
                pbsId={pbsId}
                store={ds.store}
                timeframe={usageWindow}
              />
            )}
            {view === "forecast" && (
              <CapacityForecastView forecast={forecast} query={usageWeek} />
            )}
            {view === "io" && (
              <DatastoreIOView
                pbsId={pbsId}
                store={ds.store}
                timeframe={ioWindow}
              />
            )}
          </div>
          <div className="min-w-0 flex-[1_1_280px] border-l border-t px-[18px] pb-2 pt-4">
            <h3 className="pb-3 text-[13.5px] font-semibold">Configuration</h3>
            <DatastoreConfig
              pbsId={pbsId}
              store={ds.store}
              canManage={canManage}
            />
          </div>
        </div>
        <DatastoreComment
          pbsId={pbsId}
          store={ds.store}
          canManage={canManage}
        />
      </div>
      <PBSTaskDialog
        pbsId={pbsId}
        upid={gcLog}
        title={`Garbage collection on ${ds.store}`}
        canStop={canManage}
        onClose={() => {
          setGcLog(null);
        }}
      />
    </Panel>
  );
}
