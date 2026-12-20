import { useMemo, useRef, useState } from "react";
import { Lock } from "lucide-react";
import { TableBody, TableHeader, TableRow } from "@/components/ui/table";
import { Skeleton } from "@/components/ui/skeleton";
import {
  ListSearch,
  type ListSearchHandle,
} from "@/components/list-search/ListSearch";
import { Highlight, HighlightWords } from "@/components/list-search/Highlight";
import { NoMatches } from "@/components/list-search/NoMatches";
import {
  FacetLayout,
  FacetPanel,
  FiltersToggle,
} from "@/components/list-search/FacetPanel";
import { useFiltersPanel } from "@/components/list-search/useFiltersPanel";
import {
  EMPTY_QUERY,
  filterRows,
  isSearching,
  sameFilter,
} from "@/lib/list-search/engine";
import { liveWords } from "@/lib/list-search/parse";
import {
  isEnumFilter,
  type EnumFilter,
  type ListFilter,
  type ListQuery,
} from "@/lib/list-search/types";
import type { ColumnDef } from "@/hooks/useColumnLayout";
import { useDataTable } from "@/hooks/useDataTable";
import { usePermissions } from "@/hooks/usePermissions";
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
import { archiveHasActions } from "../lib/archive-actions";
import { archiveSearch, NO_GUEST } from "../lib/archive-search";

/** The "Only archives no guest holds" box, as the search's Guest chip. */
const ORPHANS: EnumFilter = { field: "guest", op: "is", values: [NO_GUEST] };

/** A Guest filter the orphans box replaces: an "is", or a "not" naming None. */
const contradictsOrphans = (f: ListFilter) =>
  f.field === "guest" &&
  isEnumFilter(f) &&
  (f.op === "is" ||
    f.values.some((v) => v.toLowerCase() === NO_GUEST.toLowerCase()));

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
          <span className="font-medium">
            <Highlight text={a.guest_name} />
          </span>{" "}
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

/** For a caller offered no action on any listed archive. */
const COLUMNS_NO_ACTIONS = COLUMNS.filter((c) => c.key !== "actions");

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
  // The archives choose the column set, so the list mounts with them (again
  // when they follow a failed first read): its column layout then starts from
  // that set, not from an empty list's.
  if (isLoading) return <Skeleton className="h-64 w-full rounded-[10px]" />;
  return (
    <ArchiveList
      key={data === undefined ? "none" : "listed"}
      data={data}
      error={error}
      ctx={ctx}
    />
  );
}

function ArchiveList({
  data,
  error,
  ctx,
}: {
  data: PVEBackupArchiveListed[] | undefined;
  error: Error | null;
  ctx: ArchiveCtx;
}) {
  const [query, setQuery] = useState<ListQuery>(EMPTY_QUERY);
  const searchHandle = useRef<ListSearchHandle>(null);
  const filtersPanel = useFiltersPanel();
  const archives = useMemo(() => data ?? [], [data]);
  // An archive no guest holds the VMID of is a cleanup candidate, or the only
  // copy of a guest that was deleted: one filter away.
  const orphansOnly = query.filters.some((f) => sameFilter(f, ORPHANS));
  const orphans = useMemo(
    () => archives.filter((a) => a.guest_name === null).length,
    [archives],
  );
  const filtered = useMemo(
    () => filterRows(archiveSearch, archives, query),
    [archives, query],
  );
  const words = useMemo(
    () => liveWords(archiveSearch, query.text),
    [query.text],
  );
  // No Actions column where no archive offers one, by ArchiveRowActions' own
  // rule: a container's archive offers nothing on view:vm alone.
  const { hasPermission } = usePermissions();
  const anyRowAction = useMemo(
    () => archives.some((a) => archiveHasActions(a, hasPermission)),
    [archives, hasPermission],
  );
  const { layout, rows, toggle, directionFor } = useDataTable(
    "pve-backup-archives",
    anyRowAction ? COLUMNS : COLUMNS_NO_ACTIONS,
    filtered,
    rowKey,
  );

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
        !isSearching(archiveSearch, query)
          ? `${String(archives.length)} listed`
          : `${String(filtered.length)} of ${String(archives.length)}`
      }
      actions={
        <>
          {(orphans > 0 || orphansOnly) && (
            <label className="flex items-center gap-1.5 text-sm">
              <input
                type="checkbox"
                checked={orphansOnly}
                onChange={(e) => {
                  // Only this filter changes: "Guest is not X" beside it stays.
                  // Ticking replaces a Guest "is", and a "not" naming None.
                  setQuery({
                    ...query,
                    filters: e.target.checked
                      ? [
                          ...query.filters.filter(
                            (f) => !contradictsOrphans(f),
                          ),
                          ORPHANS,
                        ]
                      : query.filters.filter((f) => !sameFilter(f, ORPHANS)),
                  });
                }}
              />
              Only archives no guest holds ({orphans})
            </label>
          )}
          {layout.isCustomized && <ResetColumnsButton layout={layout} />}
        </>
      }
    >
      {archives.length > 0 && (
        <div className="flex flex-wrap items-start gap-2 px-[18px] pb-3">
          <ListSearch
            handle={searchHandle}
            schema={archiveSearch}
            rows={archives}
            query={query}
            onQueryChange={setQuery}
            aria-label="Search archives"
            placeholder="Search, or type a guest, storage or format"
            className="min-w-[min(100%,16rem)] flex-[1_1_20rem] sm:max-w-2xl"
          />
          <FiltersToggle
            open={filtersPanel.open}
            onOpenChange={filtersPanel.setOpen}
            count={query.filters.length}
          />
        </div>
      )}
      <FacetLayout
        open={filtersPanel.open && archives.length > 0}
        onOpenChange={filtersPanel.setOpen}
        panel={
          <FacetPanel
            schema={archiveSearch}
            rows={archives}
            query={query}
            onQueryChange={setQuery}
          />
        }
      >
        {archives.length === 0 ? (
          <p className="px-[18px] py-6 text-center text-sm text-muted-foreground">
            No archives on the backup storages Nexara has listed.
          </p>
        ) : filtered.length === 0 ? (
          <NoMatches
            schema={archiveSearch}
            rows={archives}
            query={query}
            onQueryChange={setQuery}
            onDone={() => {
              searchHandle.current?.focus();
            }}
          />
        ) : (
          <HighlightWords words={words}>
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
          </HighlightWords>
        )}
      </FacetLayout>
    </Panel>
  );
}
