import { useState } from "react";
import { useTranslation } from "react-i18next";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { DateTime } from "@/components/DateTime";
import { Panel } from "@/components/page/Panel";
import { Stat, StatStrip } from "@/components/page/StatStrip";
import { ShowMoreToggle } from "@/components/page/ShowMoreToggle";
import { useShowMore } from "@/hooks/useShowMore";
import {
  usePBSSnapshotsByBackupID,
  useDeleteSnapshot,
  usePBSServers,
} from "@/features/backup/api/backup-queries";
import { ProviderBadge } from "@/features/backup/components/ProviderIdentity";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { usePermissions } from "@/hooks/usePermissions";
import { describeError } from "@/lib/api-error";
import { RestoreDialog } from "@/features/backup/components/RestoreDialog";
import { FileRestoreDialog } from "@/features/backup/components/FileRestoreDialog";
import { BackupTime } from "@/features/backup/components/BackupTime";
import { pbsSnapshotKey } from "@/features/backup/lib/pbs-namespace";
import type { PBSSnapshot } from "@/features/backup/types/backup";
import { FolderOpen, Lock, Trash2 } from "lucide-react";
import { formatBytes, formatExactDateTime } from "@/lib/format";

// The exact time, which names the backup a delete is for.
function formatUnixTime(ts: number): string {
  return formatExactDateTime(ts * 1000);
}

interface BackupPanelProps {
  vmid: number;
  clusterId: string;
  nodeName: string;
  kind: "vm" | "ct";
}

export function BackupPanel({
  vmid,
  clusterId,
  nodeName,
  kind,
}: BackupPanelProps) {
  const { t } = useTranslation("backup");
  // A backup and a restore take manage:backup, a delete delete:backup: on the
  // PBS server's cluster, or across the install for a server attached to none.
  // Only a role without the install-wide grant needs the servers to tell.
  const { hasPermission, hasGlobalPermission } = usePermissions();
  const canBackUp = hasPermission("manage", "backup");
  // File restore also takes view on the guest's kind.
  const canViewGuest = hasPermission(
    "view",
    kind === "vm" ? "vm" : "container",
  );
  const deleteAnywhere = hasGlobalPermission("delete", "backup");
  const deleteSomewhere = hasPermission("delete", "backup");
  const { data: pbsServers } = usePBSServers(
    deleteSomewhere && !deleteAnywhere,
  );
  const canDeleteFrom = (pbsId: string) =>
    deleteAnywhere ||
    (deleteSomewhere &&
      pbsServers?.find((s) => s.id === pbsId)?.cluster_id != null);
  const backupId = String(vmid);
  const {
    data: backups,
    isLoading,
    error,
  } = usePBSSnapshotsByBackupID(clusterId, backupId);
  const snapshots = backups?.items;
  // No Actions column where no row offers one: a role with none of them, or a
  // list read from the cluster's last storage reading (see the cell).
  const anyRowAction =
    backups?.storage_unread !== true &&
    (canBackUp ||
      (snapshots ?? []).some((s) => canDeleteFrom(s.pbs_server_id)));
  const [deleteTarget, setDeleteTarget] = useState<PBSSnapshot | null>(null);
  const [browsing, setBrowsing] = useState<PBSSnapshot | null>(null);
  const [deleteError, setDeleteError] = useState<string | null>(null);

  const deleteMutation = useDeleteSnapshot(true);
  // The dialog shows a failed delete itself, and one that lands after it was
  // closed is toasted instead. Told apart by the snapshot it is for.
  const settleDelete = useSaveOutcome(
    deleteTarget ? pbsSnapshotKey(deleteTarget) : null,
  );

  const handleDelete = () => {
    if (!deleteTarget) return;
    setDeleteError(null);
    settleDelete(
      deleteMutation.mutateAsync({
        pbsId: deleteTarget.pbs_server_id,
        store: deleteTarget.datastore,
        body: {
          ns: deleteTarget.ns,
          backup_type: deleteTarget.backup_type,
          backup_id: deleteTarget.backup_id,
          backup_time: deleteTarget.backup_time,
        },
      }),
      {
        action: t("guestBackupDeleteAction", {
          backup: `${deleteTarget.backup_type}/${deleteTarget.backup_id}`,
          time: formatUnixTime(deleteTarget.backup_time),
        }),
        onSuccess: () => {
          setDeleteTarget(null);
        },
        onError: (err) => {
          setDeleteError(describeError(err) || "Delete failed");
        },
      },
    );
  };

  const hasSnapshots = !error && snapshots && snapshots.length > 0;
  const sorted = hasSnapshots
    ? [...snapshots].sort((a, b) => b.backup_time - a.backup_time)
    : [];
  const list = useShowMore(sorted.length);

  if (isLoading) {
    return <Skeleton className="h-40 w-full" />;
  }

  const latest: PBSSnapshot | undefined = sorted[0];
  const unverified = sorted.filter((snap) => !snap.verified).length;

  return (
    <div className="space-y-4">
      <Panel
        flush
        title={
          <span className="inline-flex items-center gap-2">
            <ProviderBadge provider="pbs" />
            PBS backups
          </span>
        }
        aside={
          hasSnapshots
            ? `${String(sorted.length)} on Proxmox Backup Server${unverified > 0 ? `, ${String(unverified)} not verified` : ", all verified"}`
            : undefined
        }
      >
        {backups?.storage_unread && (
          <p className="px-[18px] pb-3 text-[12.5px] text-amber-700 dark:text-amber-400">
            {t("guestBackupsStorageUnread")}
          </p>
        )}
        {error ? (
          <p className="px-[18px] py-6 text-sm text-destructive">
            Failed to load backups: {error.message}
          </p>
        ) : !hasSnapshots ? (
          <p className="px-[18px] pb-5 text-sm text-muted-foreground">
            {t("guestNoPBSBackups", {
              kind: kind === "ct" ? "CT" : "VM",
              vmid: backupId,
            })}
          </p>
        ) : (
          <>
            {latest && (
              <StatStrip className="pb-4">
                <Stat label="Backups" value={String(sorted.length)} />
                <Stat
                  label="Latest"
                  value={
                    <DateTime
                      value={latest.backup_time * 1000}
                      auto="relative"
                      compact
                    />
                  }
                />
                <Stat
                  label="Latest size"
                  value={formatBytes(latest.size)}
                  sub={`on ${latest.datastore}`}
                />
              </StatStrip>
            )}
            {!backups.storage_unread && (
              <p className="px-[18px] pb-3 text-[12.5px] text-muted-foreground">
                {t("guestSnapshotsSharedDatastore")}
              </p>
            )}
            <div className="border-t">
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>Time</TableHead>
                    <TableHead className="hidden sm:table-cell">Type</TableHead>
                    <TableHead>Datastore</TableHead>
                    <TableHead className="hidden text-right md:table-cell">
                      Size
                    </TableHead>
                    <TableHead className="hidden md:table-cell">
                      Verified
                    </TableHead>
                    <TableHead className="hidden md:table-cell">
                      Protected
                    </TableHead>
                    {anyRowAction && (
                      <TableHead className="w-24">
                        <span className="sr-only">Actions</span>
                      </TableHead>
                    )}
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {sorted.map((snap, i) => (
                    <TableRow
                      key={pbsSnapshotKey(snap)}
                      hidden={list.isHidden(i)}
                    >
                      <TableCell>
                        {/* Below md, a phone either way up, the Size, Verified
                            and Protected columns are hidden: a lock here says a
                            backup is protected, a badge under its datastore
                            that it is verified. */}
                        {snap.protected && (
                          <Lock
                            className="mr-1.5 inline h-3 w-3 text-muted-foreground md:hidden"
                            aria-label="Protected"
                          />
                        )}
                        <BackupTime unixSeconds={snap.backup_time} />
                      </TableCell>
                      <TableCell className="hidden text-muted-foreground sm:table-cell">
                        {snap.backup_type.toUpperCase()}
                      </TableCell>
                      <TableCell>
                        {snap.datastore}
                        {snap.ns !== "" && (
                          <span className="text-muted-foreground">{` / ${snap.ns}`}</span>
                        )}
                        {snap.verified && (
                          <div className="mt-1 md:hidden">
                            <Badge variant="healthy">Verified</Badge>
                          </div>
                        )}
                      </TableCell>
                      <TableCell className="hidden text-right font-mono text-[12.5px] md:table-cell">
                        {formatBytes(snap.size)}
                      </TableCell>
                      <TableCell className="hidden md:table-cell">
                        {snap.verified ? (
                          <Badge variant="healthy">Verified</Badge>
                        ) : (
                          <span className="text-muted-foreground">No</span>
                        )}
                      </TableCell>
                      <TableCell className="hidden md:table-cell">
                        {snap.protected ? (
                          <Badge variant="outline">Protected</Badge>
                        ) : (
                          <span className="text-muted-foreground">No</span>
                        )}
                      </TableCell>
                      {anyRowAction && (
                        <TableCell>
                          {/* Listed by the cluster's last storage reading, not a
                              live one: whose guest it is rests on remembered
                              data, so nothing is restored or deleted from here. */}
                          {!backups.storage_unread && (
                            <div className="flex items-center justify-end gap-1">
                              {canBackUp && (
                                <RestoreDialog
                                  snapshot={snap}
                                  pbsId={snap.pbs_server_id}
                                  defaultClusterId={clusterId}
                                  defaultNode={nodeName}
                                />
                              )}
                              {canBackUp && canViewGuest && (
                                <Button
                                  variant="ghost"
                                  size="sm"
                                  className="h-7 w-7 p-0 text-muted-foreground"
                                  title={t("fileRestore.action")}
                                  aria-label={t("fileRestore.action")}
                                  onClick={() => {
                                    setBrowsing(snap);
                                  }}
                                >
                                  <FolderOpen className="h-4 w-4" />
                                </Button>
                              )}
                              {canDeleteFrom(snap.pbs_server_id) && (
                                <Button
                                  variant="ghost"
                                  size="sm"
                                  className="h-7 w-7 p-0 text-muted-foreground hover:text-destructive"
                                  title="Delete backup"
                                  aria-label="Delete backup"
                                  onClick={() => {
                                    setDeleteTarget(snap);
                                  }}
                                  disabled={snap.protected}
                                >
                                  <Trash2 className="h-4 w-4" />
                                </Button>
                              )}
                            </div>
                          )}
                        </TableCell>
                      )}
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            </div>
            <ShowMoreToggle list={list} />
          </>
        )}
      </Panel>

      {browsing && (
        <FileRestoreDialog
          source={{
            kind: "snapshot",
            ref: {
              clusterId,
              pbsServerId: browsing.pbs_server_id,
              datastore: browsing.datastore,
              ns: browsing.ns,
              backupType: browsing.backup_type,
              backupId: browsing.backup_id,
              backupTime: browsing.backup_time,
              targetNode: nodeName,
            },
          }}
          name={`${browsing.backup_type}/${browsing.backup_id}`}
          isVM={browsing.backup_type === "vm"}
          onClose={() => {
            setBrowsing(null);
          }}
        />
      )}

      {/* Delete Confirmation Dialog */}
      {deleteTarget && (
        <Dialog
          open={!!deleteTarget}
          onOpenChange={(open) => {
            if (!open) {
              setDeleteTarget(null);
              setDeleteError(null);
            }
          }}
        >
          <DialogContent>
            <DialogHeader>
              <DialogTitle>Delete backup</DialogTitle>
              <DialogDescription>
                Are you sure you want to delete the backup from{" "}
                <strong>{formatUnixTime(deleteTarget.backup_time)}</strong> on{" "}
                <strong>{deleteTarget.datastore}</strong>? This cannot be
                undone.
              </DialogDescription>
            </DialogHeader>
            {deleteError && (
              <p className="text-sm text-destructive">{deleteError}</p>
            )}
            <DialogFooter>
              <Button
                variant="outline"
                onClick={() => {
                  setDeleteTarget(null);
                  setDeleteError(null);
                }}
              >
                Cancel
              </Button>
              <Button
                variant="destructive"
                onClick={handleDelete}
                disabled={deleteMutation.isPending}
              >
                {deleteMutation.isPending ? "Deleting..." : "Delete"}
              </Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      )}
    </div>
  );
}
