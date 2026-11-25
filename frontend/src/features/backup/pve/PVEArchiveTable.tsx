import { useMemo, useState } from "react";
import { Lock, Search } from "lucide-react";
import { TableBody, TableHeader, TableRow } from "@/components/ui/table";
import { Input } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";
import type { ColumnDef } from "@/hooks/useColumnLayout";
import { useDataTable } from "@/hooks/useDataTable";
import { DataTableFrame } from "@/components/DataTableFrame";
import { DataTableHeadRow } from "@/components/DataTableHeadCells";
import { DataTableCells } from "@/components/DataTableCells";
import { ResetColumnsButton } from "@/components/ResetColumnsButton";
import { Panel } from "@/components/page/Panel";
import { formatBytes } from "@/lib/format";
import { ArchiveRowActions } from "../components/ArchiveRowActions";
import { NotesNameAnother } from "../components/NotesNameAnother";
import { BackupTime } from "../components/BackupTime";
import {
  usePVEBackupArchives,
  usePVEBackupStorages,
} from "../api/backup-queries";
import type { PVEBackupArchiveListed } from "../types/backup";

/** Past this many rows the list asks for a search rather than drawing more. */
const MAX_ROWS = 500;

type Key =
  | "guest"
  | "cluster"
  | "time"
  | "storage"
  | "format"
  | "size"
  | "notes"
  | "protected"
  | "actions";

interface ArchiveCtx {
  /** cluster/storage/node of each listing whose last read worked; null
   *  until the listings have been read. */
  listed: ReadonlySet<string> | null;
}

const listingKey = (l: { cluster_id: string; storage: string; node: string }) =>
  `${l.cluster_id}/${l.storage}/${l.node}`;

const COLUMNS: ColumnDef<PVEBackupArchiveListed, Key, ArchiveCtx>[] = [
  {
    key: "guest",
    label: "Guest",
    width: 190,
    sortValue: (a) => a.guest_name ?? "",
    cell: (a) =>
      a.guest_name !== null ? (
        <span>
          <span className="font-medium">{a.guest_name}</span>{" "}
          <span className="font-mono text-xs text-muted-foreground">
            {a.guest_type === "lxc" ? "CT" : "VM"} {a.vmid}
          </span>
          <NotesNameAnother
            notes={a.notes}
            guestName={a.guest_name}
            notGuests={[a.cluster_name, a.node]}
          />
        </span>
      ) : (
        <span className="text-amber-700 dark:text-amber-400">
          {a.vmid !== null
            ? `No guest holds VMID ${String(a.vmid)}`
            : "No VMID"}
        </span>
      ),
  },
  {
    key: "cluster",
    label: "Cluster",
    width: 120,
    hideBelowMd: true,
    sortValue: (a) => a.cluster_name,
    cell: (a) => a.cluster_name,
  },
  {
    key: "time",
    label: "Time",
    width: 240,
    sortValue: (a) => a.ctime,
    cell: (a) => <BackupTime unixSeconds={a.ctime} />,
  },
  {
    key: "storage",
    label: "Storage",
    width: 150,
    sortValue: (a) => `${a.storage} ${a.node}`,
    cell: (a) => (
      <span>
        {a.storage}
        {a.node && <span className="text-muted-foreground"> on {a.node}</span>}
      </span>
    ),
  },
  {
    key: "format",
    label: "Format",
    width: 90,
    hideBelowMd: true,
    sortValue: (a) => a.format,
    cell: (a) => <span className="font-mono text-xs">{a.format}</span>,
  },
  {
    key: "size",
    label: "Size",
    width: 100,
    align: "right",
    sortValue: (a) => a.size,
    cell: (a) => (
      <span className="font-mono text-xs">{formatBytes(a.size)}</span>
    ),
  },
  {
    key: "notes",
    label: "Notes",
    width: 180,
    hideBelowMd: true,
    sortValue: (a) => a.notes,
    cell: (a) => a.notes,
  },
  {
    key: "protected",
    label: "Protected",
    width: 100,
    sortValue: (a) => (a.protected ? 1 : 0),
    cell: (a) =>
      a.protected ? (
        <Lock
          className="h-3.5 w-3.5 text-muted-foreground"
          aria-label="Protected"
        />
      ) : null,
  },
  {
    key: "actions",
    label: "Actions",
    width: 120,
    align: "right",
    fixed: true,
    cell: (a, ctx) =>
      ctx.listed && (
        <ArchiveRowActions
          archive={a}
          readable={ctx.listed.has(listingKey(a))}
        />
      ),
  },
];

const rowKey = (a: PVEBackupArchiveListed) =>
  `${a.cluster_id}/${a.storage}/${a.node}/${a.volid}`;

/**
 * Every backup Proxmox VE lists on the clusters' backup storages, newest
 * first. An archive whose VMID no guest holds is flagged: a cleanup candidate,
 * or the only copy of a guest that was deleted.
 */
export function PVEArchiveTable() {
  const { data, isLoading, error } = usePVEBackupArchives();
  // The tab reads the listings already; an action needs its archive's.
  const storages = usePVEBackupStorages();
  const ctx = useMemo<ArchiveCtx>(
    () => ({
      listed: storages.data
        ? new Set(
            storages.data.filter((l) => l.state === "listed").map(listingKey),
          )
        : null,
    }),
    [storages.data],
  );
  const [search, setSearch] = useState("");
  const archives = useMemo(() => data ?? [], [data]);
  // An archive no guest holds the VMID of is a cleanup candidate, or the only
  // copy of a guest that was deleted: one filter away.
  const [orphansOnly, setOrphansOnly] = useState(false);
  const orphans = useMemo(
    () => archives.filter((a) => a.guest_name === null).length,
    [archives],
  );
  const filtered = useMemo(() => {
    const q = search.trim().toLowerCase();
    return archives.filter(
      (a) =>
        (!orphansOnly || a.guest_name === null) &&
        (q === "" ||
          (a.guest_name ?? "").toLowerCase().includes(q) ||
          String(a.vmid ?? "").includes(q) ||
          a.notes.toLowerCase().includes(q) ||
          a.storage.toLowerCase().includes(q)),
    );
  }, [archives, search, orphansOnly]);
  const { layout, rows, toggle, directionFor } = useDataTable(
    "pve-backup-archives",
    COLUMNS,
    filtered,
    rowKey,
  );

  if (isLoading) return <Skeleton className="h-64 w-full rounded-[10px]" />;
  if (error) {
    return (
      <Panel>
        <p className="text-sm text-destructive">
          Could not load the archives: {error.message}
        </p>
      </Panel>
    );
  }

  const shown = rows.slice(0, MAX_ROWS);
  return (
    <Panel
      flush
      title="Archives"
      aside={
        search.trim() === "" && !orphansOnly
          ? `${String(archives.length)} listed`
          : `${String(filtered.length)} of ${String(archives.length)}`
      }
      actions={
        <>
          <div className="relative">
            <Search
              className="pointer-events-none absolute left-2.5 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground"
              aria-hidden="true"
            />
            <Input
              aria-label="Search archives"
              placeholder="Guest, VMID, notes or storage"
              value={search}
              onChange={(e) => {
                setSearch(e.target.value);
              }}
              className="h-8 w-60 pl-8"
            />
          </div>
          {(orphans > 0 || orphansOnly) && (
            <label className="flex items-center gap-1.5 text-sm">
              <input
                type="checkbox"
                checked={orphansOnly}
                onChange={(e) => {
                  setOrphansOnly(e.target.checked);
                }}
              />
              Only archives no guest holds ({orphans})
            </label>
          )}
          {layout.isCustomized && <ResetColumnsButton layout={layout} />}
        </>
      }
    >
      {archives.length === 0 || filtered.length === 0 ? (
        <p className="px-[18px] py-6 text-center text-sm text-muted-foreground">
          {archives.length === 0
            ? "No archives on the backup storages Nexara has listed."
            : "No archive matches the search and filter."}
        </p>
      ) : (
        <>
          <DataTableFrame layout={layout}>
            <TableHeader>
              <DataTableHeadRow
                layout={layout}
                directionFor={directionFor}
                onSort={toggle}
              />
            </TableHeader>
            <TableBody>
              {shown.map((a) => (
                <TableRow key={rowKey(a)}>
                  <DataTableCells row={a} layout={layout} ctx={ctx} />
                </TableRow>
              ))}
            </TableBody>
          </DataTableFrame>
          {rows.length > MAX_ROWS && (
            <p className="px-[18px] pt-3 text-xs text-muted-foreground">
              Showing {MAX_ROWS} of {rows.length}. Search to narrow the list.
            </p>
          )}
        </>
      )}
    </Panel>
  );
}
