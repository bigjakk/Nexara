import { useTranslation } from "react-i18next";
import { toast } from "sonner";
import { Info, Lock, RefreshCw } from "lucide-react";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { Panel } from "@/components/page/Panel";
import { Stat, StatStrip } from "@/components/page/StatStrip";
import { ShowMoreToggle } from "@/components/page/ShowMoreToggle";
import { DateTime } from "@/components/DateTime";
import { useShowMore } from "@/hooks/useShowMore";
import { ApiClientError } from "@/lib/api-client";
import { describeError } from "@/lib/api-error";
import { formatBytes, formatDateTime } from "@/lib/format";
import { cn } from "@/lib/utils";
import {
  useGuestPVEArchives,
  useRefreshBackupArchives,
} from "@/features/backup/api/backup-queries";
import { ArchiveRowActions } from "@/features/backup/components/ArchiveRowActions";
import { archiveHasActions } from "@/features/backup/lib/archive-actions";
import { ProviderBadge } from "@/features/backup/components/ProviderIdentity";
import { BackupTime } from "@/features/backup/components/BackupTime";
import { storagePlaces } from "@/features/backup/lib/backup-places";
import { NotesNameAnother } from "@/features/backup/components/NotesNameAnother";
import {
  PruneArchivesDialog,
  type PrunePlace,
} from "@/features/backup/components/PruneArchivesDialog";
import { usePermissions } from "@/hooks/usePermissions";
import { useClusterNodes } from "@/features/clusters/api/cluster-queries";
import { useClusters } from "@/features/dashboard/api/dashboard-queries";
import type {
  PVEBackupArchive,
  PVEBackupListing,
} from "@/features/backup/types/backup";

/** "store01" for a shared storage, "local on pve-02" for a local one. */
function place(l: { storage: string; node: string }): string {
  return storagePlaces([l]);
}

interface PVEArchivePanelProps {
  clusterId: string;
  vmid: number;
  /** The node the guest runs on, to say which archives only another can restore. */
  nodeName: string;
  kind: "vm" | "ct";
  /** The guest's name, to flag an archive whose notes name another guest. */
  guestName?: string | undefined;
}

/**
 * The guest's backups that Proxmox VE itself lists on the cluster's backup
 * storages: vzdump archives on NFS, SMB, directory and CephFS storage, as the
 * collector last listed them. A storage it could not read, or whose backups
 * Nexara's API token may not see, says so here rather than passing for one
 * without backups.
 */
export function PVEArchivePanel({
  clusterId,
  vmid,
  nodeName,
  kind,
  guestName,
}: PVEArchivePanelProps) {
  const { t } = useTranslation("backup");
  const { data, isLoading, error } = useGuestPVEArchives(clusterId, vmid);
  const { hasPermission } = usePermissions();
  // A note naming the cluster or one of its nodes ({{cluster}}, {{node}}) is
  // not a guest's name.
  const nodes = useClusterNodes(clusterId);
  const clusters = useClusters();
  const notGuests = [
    ...(nodes.data ?? []).map((n) => n.name),
    clusters.data?.find((c) => c.id === clusterId)?.name,
  ];
  const list = useShowMore(data?.items.length ?? 0);

  if (isLoading) {
    return <Skeleton className="h-40 w-full rounded-[10px]" />;
  }
  // No view:backup here: not a failure worth a panel, as on the Veeam card.
  if (error instanceof ApiClientError && error.status === 403) return null;

  const title = (
    <span className="inline-flex items-center gap-2">
      <ProviderBadge provider="pve" />
      {t("pveGuestTitle")}
    </span>
  );
  if (error || !data) {
    return (
      <Panel title={title}>
        <p className="text-sm text-destructive">
          {describeError(error) || "Failed to load"}
        </p>
      </Panel>
    );
  }

  const items = data.items;
  const own = data.listings.filter((l) => l.state !== "registered_pbs");
  // A cluster whose only backup storage is a PBS one Nexara reads directly
  // has nothing for this panel: its backups are the PBS panel's.
  if (items.length === 0 && own.length === 0 && data.listings.length > 0) {
    return null;
  }
  // Read means listed, by a token that may see the backups there.
  const read = own.filter(
    (l) => l.listed_at !== null && l.visibility !== "none",
  );
  const problems = own.filter(
    (l) =>
      l.state === "unreadable" ||
      l.visibility === "none" ||
      l.visibility === "partial",
  );
  const latest: PVEBackupArchive | undefined = items[0];
  // No Actions column where no row offers one: a role without the backup
  // grants has a row's only for an archive of a kind it may view, which a VM's
  // former container's archives may not be.
  const anyRowAction = items.some((a) => archiveHasActions(a, hasPermission));
  const holding = storagePlaces(items);
  // An action rests on the archive's storage having been read at its last
  // listing, as the server requires.
  const listed = new Set(
    data.listings
      .filter((l) => l.state === "listed")
      .map((l) => `${l.storage}/${l.node}`),
  );
  // A prune takes delete:backup, and a storage of the guest's archives that
  // was read at its last listing.
  const prunable: PrunePlace[] = hasPermission("delete", "backup")
    ? [
        ...new Map(
          items
            .filter((a) => listed.has(`${a.storage}/${a.node}`))
            .map((a) => [
              `${a.storage}/${a.node}`,
              { storage: a.storage, node: a.node },
            ]),
        ).values(),
      ]
    : [];

  return (
    <Panel
      flush
      title={title}
      aside={
        items.length > 0
          ? t("pveGuestAside", { count: items.length, places: holding })
          : undefined
      }
      actions={
        <>
          {prunable.length > 0 && (
            <PruneArchivesDialog
              clusterId={clusterId}
              vmid={vmid}
              kind={kind}
              guestName={
                guestName ?? `${kind === "ct" ? "CT" : "VM"} ${String(vmid)}`
              }
              places={prunable}
              archives={items}
              notGuests={notGuests}
            />
          )}
          <RefreshArchivesButton clusterId={clusterId} />
        </>
      }
    >
      {problems.map((l) => (
        <ListingProblem key={`${l.storage}/${l.node}`} listing={l} />
      ))}
      {items.length === 0 ? (
        <p className="px-[18px] pb-2 text-sm text-muted-foreground">
          {read.length > 0
            ? t("pveGuestEmpty", {
                kind: kind === "ct" ? "CT" : "VM",
                vmid,
                places: storagePlaces(read),
              })
            : own.length > 0
              ? t("pveGuestNoneRead")
              : t("pveGuestNoStorages")}
        </p>
      ) : (
        <>
          {latest && (
            <StatStrip className="pb-4">
              <Stat label="Archives" value={String(items.length)} />
              <Stat
                label="Latest"
                value={
                  <DateTime
                    value={latest.ctime * 1000}
                    auto="relative"
                    compact
                  />
                }
              />
              <Stat
                label="Latest size"
                value={formatBytes(latest.size)}
                sub={`on ${place(latest)}`}
              />
            </StatStrip>
          )}
          <div className="border-t">
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>Time</TableHead>
                  <TableHead>Storage</TableHead>
                  <TableHead className="hidden md:table-cell">Format</TableHead>
                  <TableHead className="hidden text-right md:table-cell">
                    Size
                  </TableHead>
                  <TableHead className="hidden md:table-cell">Notes</TableHead>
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
                {items.map((a, i) => (
                  <TableRow
                    key={`${a.storage}/${a.node}/${a.volid}`}
                    hidden={list.isHidden(i)}
                  >
                    <TableCell>
                      {/* Below md, a phone either way up, the Protected column
                          is hidden: a lock says it here, ahead of a time that
                          may wrap. */}
                      {a.protected && (
                        <Lock
                          className="mr-1.5 inline h-3 w-3 text-muted-foreground md:hidden"
                          aria-label="Protected"
                        />
                      )}
                      <BackupTime unixSeconds={a.ctime} />
                      <NotesNameAnother
                        notes={a.notes}
                        guestName={guestName}
                        notGuests={notGuests}
                      />
                    </TableCell>
                    <TableCell>
                      {a.storage}{" "}
                      <span className="text-muted-foreground">
                        {a.node || a.storage_type}
                      </span>
                      {a.node !== "" && a.node !== nodeName && (
                        <div className="mt-0.5 flex items-center gap-1 text-[11.5px] text-amber-700 dark:text-amber-400">
                          <Info className="h-3 w-3" aria-hidden="true" />
                          {t("pveOnlyNodeRestores", { node: a.node })}
                        </div>
                      )}
                    </TableCell>
                    <TableCell className="hidden font-mono text-[12.5px] md:table-cell">
                      {a.format}
                    </TableCell>
                    <TableCell className="hidden text-right font-mono text-[12.5px] md:table-cell">
                      {formatBytes(a.size)}
                    </TableCell>
                    <TableCell className="hidden max-w-[18rem] truncate md:table-cell">
                      {a.notes}
                    </TableCell>
                    <TableCell className="hidden md:table-cell">
                      {a.protected ? (
                        <Badge variant="outline" className="gap-1">
                          <Lock className="h-3 w-3" aria-hidden="true" />
                          Protected
                        </Badge>
                      ) : (
                        <span className="text-muted-foreground">No</span>
                      )}
                    </TableCell>
                    {anyRowAction && (
                      <TableCell>
                        <ArchiveRowActions
                          archive={a}
                          readable={listed.has(`${a.storage}/${a.node}`)}
                          defaultNode={nodeName}
                        />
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
  );
}

/**
 * Lists the cluster's backup storages now, rather than at the collector's next
 * pass. The server answers once the listing is done, or after 45 seconds with
 * the listing still going, which then updates the list when it ends.
 */
function RefreshArchivesButton({ clusterId }: { clusterId: string }) {
  const { t } = useTranslation("backup");
  const refresh = useRefreshBackupArchives();
  return (
    <Button
      variant="outline"
      size="sm"
      className="gap-1.5"
      disabled={refresh.isPending}
      title={t("pveRefreshHint")}
      onClick={() => {
        refresh.mutate(clusterId, {
          onSuccess: (r) => {
            if (r.status === "listing") toast.info(t("pveRefreshStillListing"));
          },
        });
      }}
    >
      <RefreshCw
        className={cn("h-3.5 w-3.5", refresh.isPending && "animate-spin")}
        aria-hidden="true"
      />
      {refresh.isPending ? t("pveRefreshing") : t("pveRefresh")}
    </Button>
  );
}

/** One listing that could not say everything: unread, or partly unseen. */
function ListingProblem({ listing }: { listing: PVEBackupListing }) {
  const { t } = useTranslation("backup");
  const where = place(listing);
  let text: string;
  if (listing.state === "unreadable") {
    text = listing.listed_at
      ? t("pveListingUnreadable", {
          place: where,
          error: listing.error,
          when: formatDateTime(listing.listed_at, "—", "relative"),
        })
      : t("pveListingNeverRead", { place: where, error: listing.error });
  } else if (listing.visibility === "none") {
    text = t("pveVisibilityNone", { place: where });
  } else {
    text = t("pveVisibilityPartial", { place: where });
  }
  return (
    <p className="px-[18px] pb-3 text-[12.5px] text-amber-700 dark:text-amber-400">
      {text}
    </p>
  );
}
