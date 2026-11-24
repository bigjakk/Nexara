import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Play } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { Panel } from "@/components/page/Panel";
import { DateTime } from "@/components/DateTime";
import { usePermissions } from "@/hooks/usePermissions";
import { ApiClientError } from "@/lib/api-client";
import {
  useGuestBackupCoverage,
  useGuestPVEArchives,
} from "@/features/backup/api/backup-queries";
import {
  StateText,
  type StateTone,
} from "@/features/backup/components/StateText";
import { storagePlaces } from "@/features/backup/lib/backup-places";
import type { BackupCoverageEntry } from "@/features/backup/types/backup";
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
      ...(entry.veeam ? [t("providerNameVeeam")] : []),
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
