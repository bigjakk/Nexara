import { TableBody, TableHeader, TableRow } from "@/components/ui/table";
import type { ColumnDef } from "@/hooks/useColumnLayout";
import { useDataTable } from "@/hooks/useDataTable";
import { DataTableFrame } from "@/components/DataTableFrame";
import { DataTableHeadRow } from "@/components/DataTableHeadCells";
import { DataTableCells } from "@/components/DataTableCells";
import { ResetColumnsButton } from "@/components/ResetColumnsButton";
import { Panel } from "@/components/page/Panel";
import { DateTime } from "@/components/DateTime";
import { formatBytes } from "@/lib/format";
import { StateText } from "../components/StateText";
import type { PVEBackupStorage } from "../types/backup";

const TYPE_LABELS: Record<string, string> = {
  nfs: "NFS",
  cifs: "SMB/CIFS",
  dir: "Directory",
  cephfs: "CephFS",
  glusterfs: "GlusterFS",
  btrfs: "BTRFS",
  pbs: "PBS",
};

function storageTypeLabel(type: string): string {
  return TYPE_LABELS[type] ?? type;
}

/** How a storage's last listing went, and what the token may see there. */
function ListingState({ s }: { s: PVEBackupStorage }) {
  if (s.state === "registered_pbs") {
    return <StateText tone="idle">Counted under PBS</StateText>;
  }
  if (s.state === "unreadable") {
    return (
      <div>
        <StateText tone="warn">
          {s.listed_at ? (
            <>
              Not read since <DateTime value={s.listed_at} auto="relative" />
            </>
          ) : (
            "Never read"
          )}
        </StateText>
        {s.error && (
          <p className="mt-0.5 text-xs text-muted-foreground">{s.error}</p>
        )}
      </div>
    );
  }
  if (s.visibility === "none" || s.visibility === "partial") {
    return (
      <div>
        <StateText tone="warn">
          {s.visibility === "none"
            ? "Token can't see backups here"
            : "Token sees some guests' backups only"}
        </StateText>
        <p className="mt-0.5 text-xs text-muted-foreground">
          Needs Datastore.Allocate, or Datastore.AllocateSpace and VM.Backup
        </p>
      </div>
    );
  }
  return (
    <div>
      <StateText tone="ok">
        Listed {s.listed_at && <DateTime value={s.listed_at} auto="relative" />}
      </StateText>
      {s.storage_type === "pbs" && (
        <p className="mt-0.5 text-xs text-muted-foreground">
          PBS server not registered in Nexara
        </p>
      )}
    </div>
  );
}

type Key =
  | "storage"
  | "cluster"
  | "type"
  | "archives"
  | "guests"
  | "size"
  | "newest"
  | "listing";

const dash = <span className="text-muted-foreground">—</span>;

const COLUMNS: ColumnDef<PVEBackupStorage, Key>[] = [
  {
    key: "storage",
    label: "Storage",
    width: 180,
    sortValue: (s) => `${s.storage} ${s.node}`,
    // The node is in the cell, not a column of its own, so a local storage's
    // rows stay told apart on a phone, where the narrow columns are dropped.
    cell: (s) => (
      <span>
        <span className="font-medium">{s.storage}</span>
        {s.node && <span className="text-muted-foreground"> on {s.node}</span>}
      </span>
    ),
  },
  {
    key: "cluster",
    label: "Cluster",
    width: 130,
    sortValue: (s) => s.cluster_name,
    cell: (s) => s.cluster_name,
  },
  {
    key: "type",
    label: "Type",
    width: 110,
    hideBelowMd: true,
    sortValue: (s) => storageTypeLabel(s.storage_type),
    cell: (s) => (
      <span className="text-muted-foreground">
        {storageTypeLabel(s.storage_type)}
      </span>
    ),
  },
  {
    key: "archives",
    label: "Archives",
    width: 90,
    align: "right",
    sortValue: (s) => s.archive_count,
    cell: (s) =>
      s.state === "registered_pbs" ? dash : String(s.archive_count),
  },
  {
    key: "guests",
    label: "Guests",
    width: 80,
    align: "right",
    hideBelowMd: true,
    sortValue: (s) => s.guest_count,
    cell: (s) => (s.state === "registered_pbs" ? dash : String(s.guest_count)),
  },
  {
    key: "size",
    label: "Size",
    width: 100,
    align: "right",
    sortValue: (s) => s.total_size,
    cell: (s) => (s.archive_count > 0 ? formatBytes(s.total_size) : dash),
  },
  {
    key: "newest",
    label: "Newest",
    width: 120,
    sortValue: (s) => s.newest_ctime || null,
    cell: (s) =>
      s.newest_ctime > 0 ? (
        <DateTime value={s.newest_ctime * 1000} auto="relative" />
      ) : (
        dash
      ),
  },
  {
    key: "listing",
    label: "Listing",
    width: 270,
    wrap: true,
    cell: (s) => <ListingState s={s} />,
  },
];

const rowKey = (s: PVEBackupStorage) =>
  `${s.cluster_id}/${s.storage}/${s.node}`;

/**
 * Every backup storage the collector lists: a shared one once per cluster, a
 * local one once per node. A storage it could not read, or whose backups the
 * token may not see, says so here rather than reading as empty.
 */
export function PVEStorageTable({
  storages,
}: {
  storages: PVEBackupStorage[];
}) {
  const { layout, rows, toggle, directionFor } = useDataTable(
    "pve-backup-storages",
    COLUMNS,
    storages,
    rowKey,
  );

  if (storages.length === 0) {
    return (
      <Panel>
        <p className="py-6 text-center text-sm text-muted-foreground">
          No backup storage has been listed yet. Nexara lists each storage that
          holds backups every few minutes.
        </p>
      </Panel>
    );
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
            onSort={toggle}
          />
        </TableHeader>
        <TableBody>
          {rows.map((s) => (
            <TableRow key={rowKey(s)}>
              <DataTableCells row={s} layout={layout} ctx={undefined} />
            </TableRow>
          ))}
        </TableBody>
      </DataTableFrame>
    </Panel>
  );
}
