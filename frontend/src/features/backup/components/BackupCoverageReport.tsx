import { useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { Badge } from "@/components/ui/badge";
import { StatusBadge } from "@/features/inventory/components/StatusBadge";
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
  setFieldFilter,
} from "@/lib/list-search/engine";
import { liveWords } from "@/lib/list-search/parse";
import type { EnumFilter, ListQuery } from "@/lib/list-search/types";
import { Panel } from "@/components/page/Panel";
import { Stat, StatStrip } from "@/components/page/StatStrip";
import { useBackupCoverage } from "../api/backup-queries";
import { coverageStats } from "../lib/backup-summary";
import { coverageNotes } from "../lib/backup-notes";
import type { BackupCoverageEntry, BackupEligibility } from "../types/backup";
import {
  COVERAGE_LABEL,
  coverageSearch,
  freshestBackup,
  PROVIDER_NAMES,
} from "../lib/coverage-search";
import { ProviderBadge } from "./ProviderIdentity";
import { StateText } from "./StateText";

/**
 * What each figure of the strip lists, as the search's Coverage chip:
 * "targets" is every guest the Backup targets figure counts, all but Veeam's
 * own.
 */
const FIGURE_FILTER: Record<
  "targets" | "recent" | "stale" | "none",
  EnumFilter
> = {
  targets: {
    field: "coverage",
    op: "is",
    values: [COVERAGE_LABEL.recent, COVERAGE_LABEL.stale, COVERAGE_LABEL.none],
  },
  recent: { field: "coverage", op: "is", values: [COVERAGE_LABEL.recent] },
  stale: { field: "coverage", op: "is", values: [COVERAGE_LABEL.stale] },
  none: { field: "coverage", op: "is", values: [COVERAGE_LABEL.none] },
};

function formatBackupAge(unixTs: number | null): string {
  if (unixTs == null) return "Never";
  const ageSec = Math.floor(Date.now() / 1000) - unixTs;
  if (ageSec < 3600) return `${String(Math.floor(ageSec / 60))}m ago`;
  if (ageSec < 86400) return `${String(Math.floor(ageSec / 3600))}h ago`;
  return `${String(Math.floor(ageSec / 86400))}d ago`;
}

const ELIGIBILITY_LABELS: Record<BackupEligibility, string> = {
  eligible: "",
  veeam_worker: "Veeam worker appliance",
  veeam_backup_server: "Veeam backup server",
};

/**
 * Which providers protect a guest. Kept separate from the coverage badge,
 * which answers "how fresh": an operator deciding whether a guest is safe
 * needs both, and collapsing them loses the case where one provider is
 * current and the other has silently stopped.
 */
function ProtectionCell({ entry }: { entry: BackupCoverageEntry }) {
  if (entry.protection === "not_eligible") {
    return (
      <span className="whitespace-nowrap text-xs text-muted-foreground">
        {ELIGIBILITY_LABELS[entry.eligibility] || "Not a backup target"}
      </span>
    );
  }
  if (entry.providers.length === 0) {
    return <span className="text-xs text-muted-foreground">—</span>;
  }
  return (
    <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
      {entry.providers.map((p) => (
        <span key={p} className="inline-flex items-center gap-1.5">
          <ProviderBadge provider={p} />
          {PROVIDER_NAMES[p]}
        </span>
      ))}
      {/*
        A name match is a guess: a rebuilt host reuses its name, so the
        backup behind it may be of the machine it replaced. Saying so is the
        entire reason match_method is carried through to the UI.
      */}
      {entry.veeam?.match_method === "name" && (
        <Badge
          variant="secondary"
          className="text-xs"
          title="Matched by name, not by SMBIOS UUID. Verify before relying on it."
        >
          name match
        </Badge>
      )}
    </div>
  );
}

/** Failing runs, or no job behind a guest with no backup or a stale one. */
function CoverageNotes({ entry }: { entry: BackupCoverageEntry }) {
  const { t } = useTranslation("backup");
  return coverageNotes(entry).map((note) => (
    <div
      key={note.key}
      className={
        note.tone === "bad"
          ? "mt-0.5 text-[11.5px] text-red-700 dark:text-red-400"
          : "mt-0.5 text-[11.5px] text-amber-700 dark:text-amber-400"
      }
    >
      {t(note.key, { count: note.count })}
    </div>
  ));
}

/** How fresh a guest's newest backup is. Only a problem takes a colour. */
function CoverageState({
  status,
}: {
  status: BackupCoverageEntry["coverage_status"];
}) {
  switch (status) {
    case "recent":
      return <StateText tone="ok">Protected</StateText>;
    case "stale":
      return <StateText tone="warn">Stale</StateText>;
    case "none":
      return <StateText tone="bad">No backup</StateText>;
    case "not_eligible":
      return <StateText tone="idle">Not a target</StateText>;
  }
}

export function BackupCoverageReport() {
  const { data: entries, isLoading, isError, error } = useBackupCoverage();
  const all = useMemo(() => entries ?? [], [entries]);
  const [query, setQuery] = useState<ListQuery>(EMPTY_QUERY);
  const searchHandle = useRef<ListSearchHandle>(null);
  const filtersPanel = useFiltersPanel();
  const filtered = useMemo(
    () => filterRows(coverageSearch, all, query),
    [all, query],
  );
  const words = useMemo(
    () => liveWords(coverageSearch, query.text),
    [query.text],
  );

  const stats = useMemo(() => coverageStats(entries ?? []), [entries]);

  if (isLoading) {
    return (
      <div className="space-y-4">
        <Skeleton className="h-24 rounded-[10px]" />
        <Skeleton className="h-64 rounded-[10px]" />
      </div>
    );
  }

  // A failed read must not render as "0 backup targets": the coverage
  // computation now fails loudly when a provider table cannot be read, and
  // an empty page would turn that into a confident all-clear.
  if (isError && !entries) {
    return (
      <Panel>
        <p className="text-sm text-destructive">
          Backup coverage could not be computed
          {error instanceof Error ? `: ${error.message}` : "."}
        </p>
      </Panel>
    );
  }

  // Each figure is also the filter for the rows below, as the search's
  // Coverage chip: pressing one shows only those guests, pressing it again
  // shows them all.
  const coverageFilters = query.filters.filter((f) => f.field === "coverage");
  const isPressed = (figure: keyof typeof FIGURE_FILTER) =>
    coverageFilters.length === 1 &&
    coverageFilters[0] !== undefined &&
    sameFilter(coverageFilters[0], FIGURE_FILTER[figure]);
  const pick = (figure: keyof typeof FIGURE_FILTER) => () => {
    setQuery({
      ...query,
      filters: setFieldFilter(
        query.filters,
        "coverage",
        isPressed(figure) ? null : FIGURE_FILTER[figure],
      ),
    });
  };

  return (
    <div className="space-y-4">
      <Panel flush aria-label="Coverage summary" bodyClassName="pt-4 pb-0">
        <StatStrip>
          <Stat
            label="Backup targets"
            value={stats.total}
            sub={
              stats.notEligible > 0
                ? `${String(stats.notEligible)} excluded (Veeam infrastructure)`
                : undefined
            }
            tone={stats.total === 0 ? "quiet" : "default"}
            selected={isPressed("targets")}
            onSelect={pick("targets")}
          />
          <Stat
            label="Protected"
            value={stats.recent}
            sub="Backed up in the last 24 hours"
            tone={stats.recent === 0 ? "quiet" : "default"}
            selected={isPressed("recent")}
            onSelect={pick("recent")}
          />
          <Stat
            label="Stale"
            value={stats.stale}
            sub="Last backup over 24 hours ago"
            tone={stats.stale === 0 ? "quiet" : "warn"}
            selected={isPressed("stale")}
            onSelect={pick("stale")}
          />
          <Stat
            label="No backup"
            value={stats.none}
            sub="No backup from any provider"
            tone={stats.none === 0 ? "quiet" : "bad"}
            selected={isPressed("none")}
            onSelect={pick("none")}
          />
        </StatStrip>
      </Panel>

      <Panel
        flush
        title="Guests"
        aside={
          isSearching(coverageSearch, query)
            ? `${String(filtered.length)} of ${String(all.length)}`
            : undefined
        }
      >
        {all.length > 0 && (
          <div className="flex flex-wrap items-start gap-2 px-[18px] pb-3">
            <ListSearch
              handle={searchHandle}
              schema={coverageSearch}
              rows={all}
              query={query}
              onQueryChange={setQuery}
              aria-label="Search guests"
              placeholder="Search, or type a guest, provider or state"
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
          open={filtersPanel.open && all.length > 0}
          onOpenChange={filtersPanel.setOpen}
          panel={
            <FacetPanel
              schema={coverageSearch}
              rows={all}
              query={query}
              onQueryChange={setQuery}
            />
          }
        >
          <HighlightWords words={words}>
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>Guest</TableHead>
                  <TableHead>Cluster</TableHead>
                  <TableHead>Status</TableHead>
                  <TableHead>Coverage</TableHead>
                  <TableHead>Protected by</TableHead>
                  <TableHead>Last backup</TableHead>
                  <TableHead className="text-right">Backups</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {filtered.length === 0 && (
                  <TableRow>
                    <TableCell
                      colSpan={7}
                      className="py-8 text-center text-sm text-muted-foreground"
                    >
                      {all.length === 0 ? (
                        "No VMs found."
                      ) : (
                        <NoMatches
                          schema={coverageSearch}
                          rows={all}
                          query={query}
                          onQueryChange={setQuery}
                          onDone={() => {
                            searchHandle.current?.focus();
                          }}
                        />
                      )}
                    </TableCell>
                  </TableRow>
                )}
                {filtered.map((entry) => (
                  <TableRow
                    key={`${entry.cluster_id}-${String(entry.vmid)}`}
                    className={
                      entry.coverage_status === "not_eligible"
                        ? "text-muted-foreground"
                        : ""
                    }
                  >
                    <TableCell className="whitespace-nowrap">
                      <span className="font-medium">
                        <Highlight
                          text={entry.name || `VM ${String(entry.vmid)}`}
                        />
                      </span>
                      <span className="ml-2 font-mono text-xs text-muted-foreground">
                        {entry.type === "qemu" ? "VM" : "CT"} {entry.vmid}
                      </span>
                    </TableCell>
                    <TableCell>{entry.cluster_name}</TableCell>
                    <TableCell>
                      <StatusBadge
                        status={entry.status}
                        runState={entry.run_state}
                      />
                    </TableCell>
                    <TableCell>
                      <CoverageState status={entry.coverage_status} />
                      <CoverageNotes entry={entry} />
                    </TableCell>
                    <TableCell>
                      <ProtectionCell entry={entry} />
                    </TableCell>
                    <TableCell className="whitespace-nowrap">
                      {formatBackupAge(freshestBackup(entry))}
                    </TableCell>
                    <TableCell className="text-right tabular-nums">
                      {entry.backup_count +
                        (entry.pve?.archive_count ?? 0) +
                        (entry.veeam?.restore_point_count ?? 0)}
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </HighlightWords>
        </FacetLayout>
      </Panel>
    </div>
  );
}
