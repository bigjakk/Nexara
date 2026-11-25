import { useState } from "react";
import { useTranslation } from "react-i18next";
import { CalendarClock, Play } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { Panel } from "@/components/page/Panel";
import { DateTime } from "@/components/DateTime";
import { usePermissions } from "@/hooks/usePermissions";
import { ApiClientError } from "@/lib/api-client";
import {
  useGuestBackupCoverage,
  useGuestBackupJobs,
  useGuestPVEArchives,
} from "@/features/backup/api/backup-queries";
import {
  StateText,
  type StateTone,
} from "@/features/backup/components/StateText";
import { storagePlaces } from "@/features/backup/lib/backup-places";
import { describeSchedule } from "@/features/backup/lib/schedule";
import type {
  BackupCoverageEntry,
  BackupJob,
} from "@/features/backup/types/backup";
import { BackupNowDialog } from "./BackupNowDialog";

const TONE: Record<BackupCoverageEntry["coverage_status"], StateTone> = {
  recent: "ok",
  stale: "warn",
  none: "bad",
  not_eligible: "idle",
};

const WORD_KEY: Record<BackupCoverageEntry["coverage_status"], string> = {
  recent: "guestVerdictRecent",
  stale: "guestVerdictStale",
  none: "guestVerdictNone",
  not_eligible: "guestVerdictNotTarget",
};

/** The newest restore point from any provider, and which one holds it. */
function newestPoint(
  entry: BackupCoverageEntry,
): { at: number; whereKey: string } | null {
  const points: { at: number; whereKey: string }[] = [];
  if (entry.latest_backup != null) {
    points.push({
      at: entry.latest_backup * 1000,
      whereKey: "providerNamePBS",
    });
  }
  if (entry.pve) {
    points.push({
      at: entry.pve.latest_archive * 1000,
      whereKey: "providerNamePVE",
    });
  }
  if (entry.veeam?.latest_restore_point) {
    points.push({
      at: Date.parse(entry.veeam.latest_restore_point),
      whereKey: "providerNameVeeam",
    });
  }
  return points.reduce<{ at: number; whereKey: string } | null>(
    (best, p) => (best === null || p.at > best.at ? p : best),
    null,
  );
}

interface GuestBackupVerdictProps {
  clusterId: string;
  vmid: number;
  nodeName: string;
  kind: "vm" | "ct";
}

/**
 * The answer to "is this guest backed up?" across every provider, above the
 * providers' own panels: the Coverage report's verdict for this one guest,
 * where its newest restore point is, and what was checked. Back up now sits
 * here rather than in one provider's panel, because it writes to whichever
 * storage the operator picks.
 */
export function GuestBackupVerdict({
  clusterId,
  vmid,
  nodeName,
  kind,
}: GuestBackupVerdictProps) {
  const { t } = useTranslation("backup");
  const { hasPermission } = usePermissions();
  const canBackUp = hasPermission("manage", "backup");
  const [backupOpen, setBackupOpen] = useState(false);
  const coverage = useGuestBackupCoverage(clusterId, vmid);
  const archives = useGuestPVEArchives(clusterId, vmid);

  if (coverage.isLoading) {
    return <Skeleton className="h-16 w-full rounded-[10px]" />;
  }
  // A template is not in the report, and a caller without view:backup is
  // refused it: either way there is no verdict to give. Any other failure is
  // said, rather than passing for no verdict.
  const entry = coverage.data ?? null;
  const failed =
    coverage.error !== null &&
    !(
      coverage.error instanceof ApiClientError && coverage.error.status === 403
    );
  if (entry === null && !failed && !canBackUp) return null;

  const backUpNow = canBackUp ? (
    <Button
      size="sm"
      className="ml-auto gap-1.5"
      onClick={() => {
        setBackupOpen(true);
      }}
    >
      <Play className="h-4 w-4" />
      Back up now
    </Button>
  ) : null;

  let checked = "";
  const listings = archives.data?.listings;
  if (entry !== null && listings) {
    // Read means listed, and listed by a token that may see the backups:
    // Proxmox shows any other token an empty storage, with no error.
    const own = listings.filter((l) => l.state !== "registered_pbs");
    const read = own.filter(
      (l) => l.listed_at !== null && l.visibility !== "none",
    );
    const unread = own.filter((l) => !read.includes(l));
    const pbs = listings.filter((l) => l.state === "registered_pbs");
    const sources = [
      ...(read.length > 0
        ? [t("guestCheckedPVE", { places: storagePlaces(read) })]
        : []),
      ...(pbs.length > 0
        ? [t("guestCheckedPBS", { places: storagePlaces(pbs) })]
        : []),
      ...(entry.veeam_checked || entry.veeam ? [t("providerNameVeeam")] : []),
      ...(unread.length > 0
        ? [t("guestCheckedNotRead", { places: storagePlaces(unread) })]
        : []),
    ];
    if (sources.length > 0) {
      checked = t("guestChecked", { sources: sources.join(" · ") });
    }
  }

  const newest = entry ? newestPoint(entry) : null;
  const count = entry
    ? entry.backup_count +
      (entry.pve?.archive_count ?? 0) +
      (entry.veeam?.restore_point_count ?? 0)
    : 0;

  return (
    <>
      <Panel aria-label={t("guestBackupVerdictLabel")}>
        <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
          {entry && (
            <StateText
              tone={TONE[entry.coverage_status]}
              className="text-[15px] font-semibold"
            >
              {t(WORD_KEY[entry.coverage_status])}
            </StateText>
          )}
          {entry && count > 0 && (
            <span>{t("guestRestorePoints", { count })}</span>
          )}
          {newest && (
            <span className="text-muted-foreground">
              {t("guestNewestOn", { where: t(newest.whereKey) })}{" "}
              <DateTime value={newest.at} auto="relative" />
            </span>
          )}
          {failed && entry === null && (
            <span className="text-sm text-destructive">
              {t("guestVerdictError", { error: coverage.error.message })}
            </span>
          )}
          {entry?.coverage_status === "none" && (
            <span className="text-muted-foreground">
              {t("guestNoProvider")}
            </span>
          )}
          {backUpNow}
        </div>
        {entry && entry.coverage_status !== "not_eligible" && (
          <BackupJobLine clusterId={clusterId} vmid={vmid} entry={entry} />
        )}
        {checked && (
          <p className="mt-1.5 text-[12.5px] text-muted-foreground">
            {checked}
          </p>
        )}
      </Panel>
      <BackupNowDialog
        open={backupOpen}
        onOpenChange={setBackupOpen}
        clusterId={clusterId}
        nodeName={nodeName}
        vmid={vmid}
        kind={kind}
      />
    </>
  );
}

/** A job's name as an operator knows it: its comment, else its id. */
function jobLabel(job: BackupJob): string {
  return job.comment?.trim() || job.id;
}

/**
 * Which Proxmox VE backup jobs cover the guest, by Proxmox's own rule, and how
 * its newest runs went. A guest in no job that runs is a warning only while it
 * has no backup or a stale one: one Veeam protects is not expected in a job.
 */
function BackupJobLine({
  clusterId,
  vmid,
  entry,
}: {
  clusterId: string;
  vmid: number;
  entry: BackupCoverageEntry;
}) {
  const { t } = useTranslation("backup");
  const jobs = useGuestBackupJobs(clusterId, vmid);
  if (jobs.isLoading) return null;
  if (!jobs.data) {
    return (
      <p className="mt-1.5 text-[12.5px] text-muted-foreground">
        {t("guestJobsUnread")}
      </p>
    );
  }
  const running = jobs.data.filter((j) => j.enabled !== 0);
  const disabled = jobs.data.filter((j) => j.enabled === 0);
  const unprotected =
    entry.coverage_status === "none" || entry.coverage_status === "stale";
  const only = running.length === 1 ? running[0] : undefined;
  const schedule = only?.schedule
    ? (describeSchedule(only.schedule) ?? only.schedule)
    : "";
  const last = entry.last_run;

  return (
    <p className="mt-1.5 flex flex-wrap items-center gap-x-1.5 gap-y-1 text-[12.5px]">
      <CalendarClock
        className="h-3.5 w-3.5 text-muted-foreground"
        aria-hidden="true"
      />
      {running.length > 0 ? (
        <span>
          {t("guestInJobs", {
            count: running.length,
            jobs: running.map(jobLabel).join(", "),
          })}
          {schedule && (
            <span className="text-muted-foreground"> · {schedule}</span>
          )}
        </span>
      ) : (
        <StateText tone={unprotected ? "warn" : "idle"}>
          {disabled.length > 0
            ? t("guestOnlyDisabledJobs", {
                count: disabled.length,
                jobs: disabled.map(jobLabel).join(", "),
              })
            : t("coverageInNoJob")}
        </StateText>
      )}
      {last &&
        (entry.failed_runs > 1 ? (
          <StateText tone="bad">
            {t("coverageRunsFailed", { count: entry.failed_runs })}
          </StateText>
        ) : (
          <span
            className={
              last.status === "failed"
                ? "text-red-700 dark:text-red-400"
                : "text-muted-foreground"
            }
          >
            ·{" "}
            {last.status === "failed"
              ? t("guestLastRunFailed")
              : t("guestLastRunOK")}{" "}
            <DateTime value={last.finished_at} auto="relative" />
          </span>
        ))}
    </p>
  );
}
