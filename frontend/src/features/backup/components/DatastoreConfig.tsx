import { useState, type ReactNode } from "react";
import type { TFunction } from "i18next";
import { useTranslation } from "react-i18next";
import { Pencil } from "lucide-react";
import { PropertyList, PropertyRow } from "@/components/page/Panel";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { formatBytes } from "@/lib/format";
import { useDatastoreConfig, usePruneJobs } from "../api/backup-queries";
import { usePBSActiveOperations } from "../api/pbs-datastore-admin-queries";
import { usePBSGCStatus } from "../api/pbs-datastore-queries";
import { dedupFactor } from "../lib/datastore-facts";
import {
  backendLabel,
  backendType,
  conflictingTasks,
  maintenanceLabel,
  unsetNotificationMode,
} from "../lib/datastore-options";
import { PBS_FEATURES, pbsOffers, usePBSVersion } from "../lib/pbs-version";
import { RETENTION_KEYS, summarizePrune } from "../lib/prune-summary";
import type { PBSDatastoreConfig } from "../types/pbs-datastore";
import { DateTime } from "@/components/DateTime";
import {
  DatastoreOptionDialog,
  type DatastoreOptionEditor,
} from "./DatastoreOptionDialogs";

interface DatastoreConfigProps {
  pbsId: string;
  store: string;
  /** manage:backup on the server's scope, which the editors take. */
  canManage: boolean;
}

const WARN_TEXT = "text-amber-700 dark:text-amber-400";

/**
 * How a datastore is set up on the server: where it lives and what runs on
 * it. A list of facts for the side of its panel, not a block of its own.
 */
export function DatastoreConfig({
  pbsId,
  store,
  canManage,
}: DatastoreConfigProps) {
  const { data: config, isLoading } = useDatastoreConfig(pbsId, store);
  const { data: gc } = usePBSGCStatus(pbsId, store);
  const version = usePBSVersion(pbsId);
  const [editing, setEditing] = useState<DatastoreOptionEditor | null>(null);
  // Prune lives outside datastore.cfg on PBS >= 2.2, so the datastore's own
  // config cannot answer "is this pruned?" on its own.
  const {
    data: pruneJobs,
    isLoading: pruneLoading,
    isError: pruneFailed,
  } = usePruneJobs(pbsId, store);
  const { t } = useTranslation("backup");
  const modeSet = (config?.["maintenance-mode"] ?? "") !== "";
  const { data: operations } = usePBSActiveOperations(pbsId, store, modeSet);

  if (isLoading) {
    return <Skeleton className="h-32" />;
  }

  if (!config) {
    return (
      <p className="text-sm text-muted-foreground">
        {t("datastoreConfig.readFailed")}
      </p>
    );
  }

  const prune = summarizePrune(config["prune-schedule"], config, pruneJobs, {
    loading: pruneLoading,
    failed: pruneFailed,
  });

  // The last run's figures, as PBS's Prune & GC view shows them: none before
  // a first run.
  const nextGC = gc?.["next-run"];
  const factor = gc === undefined ? null : dedupFactor(gc);
  // One editor per row, for a role that may change the datastore.
  const edit = (editor: DatastoreOptionEditor, label: string) =>
    canManage ? (
      <Button
        aria-label={label}
        variant="ghost"
        size="icon"
        className="-my-1 ml-1 h-6 w-6 text-muted-foreground"
        onClick={() => {
          setEditing(editor);
        }}
      >
        <Pencil className="h-3.5 w-3.5" />
      </Button>
    ) : null;
  const maintenance = maintenanceLabel(config["maintenance-mode"]);
  const backend = backendLabel(config.backend);
  const isS3 = backendType(config.backend) === "s3";
  // A field the server's version lacks shows only once something has set it.
  const offers = (floor: string, set: unknown) =>
    pbsOffers(version, floor) || set !== undefined;

  const keeps = prune.retention
    ? RETENTION_KEYS.map(([key, label]) => ({
        label,
        value: prune.retention?.[key],
      })).filter((d) => d.value != null && d.value > 0)
    : [];

  return (
    <>
      <PropertyList>
        {config.path && (
          <PropertyRow label={t("datastoreConfig.path")}>
            <span className="font-mono text-[12.5px]">{config.path}</span>
          </PropertyRow>
        )}
        {backend !== "" && (
          <PropertyRow label={t("datastoreConfig.backend")}>
            {backend}
          </PropertyRow>
        )}
        <PropertyRow label={t("datastoreConfig.gc")}>
          {config["gc-schedule"] || (
            <span className="text-muted-foreground">
              {t("datastoreConfig.notSet")}
            </span>
          )}
          {edit("gcSchedule", t("datastoreConfig.edit.gcSchedule"))}
        </PropertyRow>
        <PropertyRow label={t("datastoreConfig.nextGC")}>
          {nextGC === undefined ? "—" : <DateTime value={nextGC * 1000} />}
        </PropertyRow>
        <PropertyRow label={t("datastoreConfig.gcRemovedPending")}>
          {gc === undefined || gc.upid === null
            ? "—"
            : `${formatBytes(gc["removed-bytes"])} / ${formatBytes(gc["pending-bytes"])}`}
        </PropertyRow>
        <PropertyRow label={t("datastoreConfig.dedupFactor")}>
          {factor === null ? "—" : factor.toFixed(2)}
        </PropertyRow>
        <PropertyRow label={t("datastoreConfig.prune")}>
          {prune.scheduleLabel}
        </PropertyRow>
        {keeps.length > 0 && (
          <PropertyRow label={t("datastoreConfig.keeps")}>
            {keeps.map((d) => `${d.label} ${String(d.value)}`).join(", ")}
          </PropertyRow>
        )}
        {prune.retentionNote && (
          <PropertyRow label={t("datastoreConfig.keeps")}>
            {prune.retentionNote}
          </PropertyRow>
        )}
        {prune.lastRun && (
          <PropertyRow label={t("datastoreConfig.lastPrune")}>
            <DateTime value={prune.lastRun.at * 1000} />
          </PropertyRow>
        )}
        {prune.nextRun != null && (
          <PropertyRow label={t("datastoreConfig.nextPrune")}>
            <DateTime value={prune.nextRun * 1000} />
          </PropertyRow>
        )}
        {prune.failedJob && (
          <PropertyRow label={t("datastoreConfig.pruneJob")}>
            <span className={WARN_TEXT}>
              {t("datastoreConfig.pruneJobEnded", {
                id: prune.failedJob.id,
                state: prune.failedJob.state,
              })}
            </span>
          </PropertyRow>
        )}
        <PropertyRow label={t("datastoreConfig.verifyNew")}>
          {config["verify-new"] ? t("common:yes") : t("common:no")}
          {edit("verifyNew", t("datastoreConfig.edit.verifyNew"))}
        </PropertyRow>
        <PropertyRow label={t("datastoreConfig.notifications")}>
          {notificationSummary(config, version, t)}
          {edit("notifications", t("datastoreConfig.edit.notifications"))}
        </PropertyRow>
        {(maintenance !== null || canManage) && (
          <PropertyRow label={t("datastoreConfig.maintenance")}>
            {maintenance === null ? (
              <span className="text-muted-foreground">{t("common:none")}</span>
            ) : (
              <span className={WARN_TEXT}>{maintenance}</span>
            )}
            {operations !== undefined &&
              conflictingTasks(config["maintenance-mode"], operations) > 0 && (
                <span className="ml-1 text-muted-foreground">
                  {t("datastoreCounts.conflicting", {
                    count: conflictingTasks(
                      config["maintenance-mode"],
                      operations,
                    ),
                  })}
                </span>
              )}
            {edit("maintenance", t("datastoreConfig.edit.maintenance"))}
          </PropertyRow>
        )}
        <PropertyRow label={t("datastoreConfig.tuning")}>
          {config.tuning ? (
            <span className="font-mono text-[12.5px]">{config.tuning}</span>
          ) : (
            t("datastoreConfig.tuningDefaults")
          )}
          {edit("tuning", t("datastoreConfig.edit.tuning"))}
        </PropertyRow>
        {/* PBS offers it for a removable datastore only (OptionView.js). */}
        {config["backing-device"] !== undefined &&
          offers(PBS_FEATURES.GC_ON_UNMOUNT, config["gc-on-unmount"]) && (
            <PropertyRow label={t("datastoreConfig.gcOnUnmount")}>
              {config["gc-on-unmount"] ? t("common:yes") : t("common:no")}
              {edit("gcOnUnmount", t("datastoreConfig.edit.gcOnUnmount"))}
            </PropertyRow>
          )}
        {offers(
          PBS_FEATURES.MAX_SNAPSHOT_TIME_SKEW,
          config["max-snapshot-time-skew"],
        ) && (
          <PropertyRow label={t("datastoreConfig.timeSkew")}>
            {config["max-snapshot-time-skew"] ??
              t("datastoreConfig.timeSkewDefault")}
            {edit("timeSkew", t("datastoreConfig.edit.timeSkew"))}
          </PropertyRow>
        )}
        {/* An S3 datastore's notification limits and when their counters reset. */}
        {isS3 &&
          offers(
            PBS_FEATURES.S3_STATISTICS,
            config["notification-thresholds"],
          ) && (
            <PropertyRow label={t("datastoreConfig.thresholds")}>
              {config["notification-thresholds"] ? (
                <span className="font-mono text-[12.5px]">
                  {config["notification-thresholds"]}
                </span>
              ) : (
                <span className="text-muted-foreground">
                  {t("common:none")}
                </span>
              )}
              {edit("thresholds", t("datastoreConfig.edit.thresholds"))}
            </PropertyRow>
          )}
        {isS3 &&
          offers(
            PBS_FEATURES.S3_STATISTICS,
            config["counter-reset-schedule"],
          ) && (
            <PropertyRow label={t("datastoreConfig.counterReset")}>
              {config["counter-reset-schedule"] || (
                <span className="text-muted-foreground">
                  {t("datastoreConfig.counterResetNone")}
                </span>
              )}
              {edit("counterReset", t("datastoreConfig.edit.counterReset"))}
            </PropertyRow>
          )}
      </PropertyList>
      {editing !== null && (
        <DatastoreOptionDialog
          // One instance per opening: several rows open this component, and a
          // save settling late must not reach the editor opened after it.
          key={editing}
          pbsId={pbsId}
          store={store}
          editor={editing}
          onClose={() => {
            setEditing(null);
          }}
        />
      )}
    </>
  );
}

/**
 * The Notifications row, as PBS's Options grid words it: global settings, or
 * legacy mail, which an unset mode is before PBS 4.0.2.
 */
function notificationSummary(
  config: PBSDatastoreConfig,
  version: string,
  t: TFunction<"backup">,
): ReactNode {
  const mode = config["notification-mode"] ?? unsetNotificationMode(version);
  if (mode === "notification-system") return t("datastoreConfig.notifyGlobal");
  return t("datastoreConfig.notifySendmail", {
    user: config["notify-user"] ?? "root@pam",
  });
}
