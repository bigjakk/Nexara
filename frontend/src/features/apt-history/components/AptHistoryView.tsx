import { useId, useMemo, useState, type ReactNode } from "react";
import type { TFunction } from "i18next";
import { useTranslation } from "react-i18next";
import {
  CircleCheck,
  CircleX,
  Clock,
  Copy,
  Loader2,
  RefreshCw,
  TriangleAlert,
} from "lucide-react";

import { Panel } from "@/components/page/Panel";
import { QueryStateNotice } from "@/components/QueryStateNotice";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Segmented } from "@/components/ui/segmented";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { copyText } from "@/lib/clipboard";
import { formatExactDateTime } from "@/lib/format";
import type { HostRef } from "@/lib/host-ref";
import { cn } from "@/lib/utils";
import { useAptHistory } from "../api/apt-history-queries";
import {
  NO_APT_FILTERS,
  actionCounts,
  aptDuration,
  aptStatus,
  changesAsText,
  durationText,
  filterHistory,
  filtersActive,
  matchingChanges,
  packageTerms,
  releaseChanges,
  transactionId,
  versionsText,
  type AptHistoryFilters,
  type AptStatus,
} from "../lib/apt-history";
import { InstalledChangelogDialog } from "./InstalledChangelogDialog";
import { TermLog } from "./TermLog";
import { TransactionChangelogs } from "./TransactionChangelogs";
import type { AptHistoryEntry, AptHistoryPackage } from "../types/apt-history";

/**
 * A host's apt history as Proxmox's Update History shows it
 * (proxmox-widget-toolkit node/APTHistory.js, pve-manager 9.2.31): the apt
 * transactions newest first, filtered in the browser by status, major
 * upgrades, days, package and text, with a transaction's summary and the
 * packages it changed. Serves a Proxmox VE node and a PBS server.
 */
export function AptHistoryView({
  host,
  notice,
  termLog = true,
}: {
  host: HostRef;
  /** Replaces the failure notice for a read PBS refused, when it has something to say. */
  notice?: ((error: unknown) => ReactNode) | undefined;
  /** False hides the Terminal log tab: a PBS token may lack the privilege it needs. */
  termLog?: boolean | undefined;
}) {
  const { t } = useTranslation("apt-history");
  const ids = useId();
  const query = useAptHistory(host);
  const [filters, setFilters] = useState<AptHistoryFilters>(NO_APT_FILTERS);
  const [selected, setSelected] = useState<string | null>(null);
  const shown = useMemo(
    () => filterHistory(query.data ?? [], filters),
    [query.data, filters],
  );
  // The selection follows its transaction across reads; a filtered-out one is none.
  const entry = shown.find((e) => transactionId(e) === selected) ?? null;
  const terms = packageTerms(filters.packages);
  const set = <K extends keyof AptHistoryFilters>(
    key: K,
    value: AptHistoryFilters[K],
  ) => {
    setFilters((f) => ({ ...f, [key]: value }));
  };

  return (
    <Panel
      flush
      title={t("title")}
      aside={
        query.isFetching ? (
          <span className="flex items-center gap-1.5">
            <Loader2 className="h-3.5 w-3.5 animate-spin" />
            {t("loading")}
          </span>
        ) : undefined
      }
      actions={
        <Button
          variant="outline"
          size="sm"
          onClick={() => {
            void query.refetch();
          }}
        >
          <RefreshCw className="mr-1.5 h-3.5 w-3.5" />
          {t("reload")}
        </Button>
      }
    >
      <div className="flex flex-wrap items-end gap-3 px-[18px] pb-3">
        <Segmented
          aria-label={t("status")}
          value={filters.status}
          onValueChange={(v) => {
            set("status", v);
          }}
          options={[
            { value: "all", label: t("statuses.all") },
            { value: "ok", label: t("statuses.ok") },
            { value: "failed", label: t("statuses.failed") },
            { value: "interrupted", label: t("statuses.interrupted") },
          ]}
        />
        <Button
          variant={filters.major ? "default" : "outline"}
          size="sm"
          aria-pressed={filters.major}
          title={t("majorHint")}
          onClick={() => {
            set("major", !filters.major);
          }}
        >
          {t("major")}
        </Button>
        {(["since", "until"] as const).map((key) => (
          <div key={key} className="space-y-1">
            <Label htmlFor={`${ids}-${key}`} className="text-xs">
              {t(key)}
            </Label>
            <Input
              id={`${ids}-${key}`}
              type="date"
              className="h-8 w-40"
              value={filters[key]}
              onChange={(e) => {
                set(key, e.target.value);
              }}
            />
          </div>
        ))}
        <div className="space-y-1">
          <Label htmlFor={`${ids}-packages`} className="text-xs">
            {t("packages")}
          </Label>
          <Input
            id={`${ids}-packages`}
            className="h-8 w-44"
            value={filters.packages}
            onChange={(e) => {
              set("packages", e.target.value);
            }}
          />
        </div>
        <div className="space-y-1">
          <Label htmlFor={`${ids}-search`} className="text-xs">
            {t("search")}
          </Label>
          <Input
            id={`${ids}-search`}
            className="h-8 w-56"
            placeholder={t("searchHint")}
            value={filters.search}
            onChange={(e) => {
              set("search", e.target.value);
            }}
          />
        </div>
      </div>
      {query.data ? (
        <>
          <div className="max-h-[420px] overflow-auto border-y">
            {shown.length === 0 ? (
              <p className="px-[18px] py-3 text-sm text-muted-foreground">
                {filtersActive(filters) ? t("noMatch") : t("empty")}
              </p>
            ) : (
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>{t("columns.start")}</TableHead>
                    <TableHead>{t("columns.duration")}</TableHead>
                    <TableHead>{t("columns.command")}</TableHead>
                    <TableHead>{t("columns.changes")}</TableHead>
                    <TableHead>{t("columns.status")}</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {shown.map((e) => (
                    <TableRow
                      key={transactionId(e)}
                      className="cursor-pointer"
                      data-state={
                        transactionId(e) === selected ? "selected" : undefined
                      }
                      onClick={() => {
                        setSelected(transactionId(e));
                      }}
                    >
                      <TableCell className="whitespace-nowrap">
                        {formatExactDateTime(e["start-time"] * 1000)}
                      </TableCell>
                      <TableCell className="whitespace-nowrap">
                        <Duration entry={e} />
                      </TableCell>
                      <TableCell className="max-w-[24rem] truncate font-mono text-xs">
                        {e["command-line"]}
                      </TableCell>
                      <TableCell className="max-w-[24rem] truncate">
                        <Changes entry={e} terms={terms} />
                      </TableCell>
                      <TableCell>
                        <StatusText entry={e} />
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            )}
          </div>
          <div className="px-[18px] py-3">
            {entry ? (
              <Details host={host} entry={entry} termLog={termLog} />
            ) : (
              <p className="text-sm text-muted-foreground">{t("select")}</p>
            )}
          </div>
        </>
      ) : (
        <div className="px-[18px] pb-1">
          {notice?.(query.error) ?? (
            <QueryStateNotice
              query={query}
              subject={t("subject")}
              empty={t("empty")}
              skeletonClassName="h-48 w-full"
            />
          )}
        </div>
      )}
    </Panel>
  );
}

function Duration({ entry }: { entry: AptHistoryEntry }) {
  const { t } = useTranslation("apt-history");
  const seconds = aptDuration(entry);
  if (seconds === null) return <>-</>;
  return <>{seconds < 0 ? t("unknown") : durationText(seconds)}</>;
}

/** The Changes column: release changes first, then what each action did; with package terms, the matching changes. */
function Changes({
  entry,
  terms,
}: {
  entry: AptHistoryEntry;
  terms: string[];
}) {
  const { t } = useTranslation("apt-history");
  return <>{changesText(t, entry, terms)}</>;
}

function changesText(
  t: TFunction<"apt-history">,
  entry: AptHistoryEntry,
  terms: string[],
): string {
  const release = releaseChanges(entry.packages);
  if (terms.length > 0) {
    const changes = matchingChanges(entry.packages, terms).map((c) => {
      const text = `${c.package} ${versionsText(c)}`;
      return c.action === "upgrade"
        ? text
        : `${text} (${t(`actions.${c.action}`)})`;
    });
    return [...release, ...changes].join(", ");
  }
  const summaries = actionCounts(entry.packages).map(([action, count]) =>
    t(`summaries.${action}`, { count }),
  );
  return [...release, ...summaries].join(", ");
}

const STATUS_STYLE: Record<AptStatus, string> = {
  ok: "text-emerald-600 dark:text-emerald-400",
  failed: "text-destructive",
  interrupted: "text-amber-600 dark:text-amber-400",
  running: "text-muted-foreground",
};

function StatusText({ entry }: { entry: AptHistoryEntry }) {
  const { t } = useTranslation("apt-history");
  const status = aptStatus(entry);
  const Icon =
    status === "ok"
      ? CircleCheck
      : status === "failed"
        ? CircleX
        : status === "running"
          ? Clock
          : TriangleAlert;
  return (
    <span
      className={cn("flex items-center gap-1.5", STATUS_STYLE[status])}
      title={entry.error}
    >
      <Icon className="h-3.5 w-3.5 shrink-0" />
      <span className="truncate">
        {status === "failed" ? entry.error : t(`statuses.${status}`)}
      </span>
    </span>
  );
}

/** One transaction: when, how long, how it ended, its command, and tabs for what it changed. */
function Details({
  host,
  entry,
  termLog,
}: {
  host: HostRef;
  entry: AptHistoryEntry;
  termLog: boolean;
}) {
  const { t } = useTranslation("apt-history");
  const [tab, setTab] = useState("packages");
  const info = [
    changesText(t, entry, []),
    entry["requested-by"]
      ? t("requestedBy", { user: entry["requested-by"] })
      : "",
    entry.comment ?? "",
  ].filter((p) => p !== "");
  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-center gap-x-5 gap-y-1 text-sm">
        <span>{formatExactDateTime(entry["start-time"] * 1000)}</span>
        <span>
          <Duration entry={entry} />
        </span>
        <StatusText entry={entry} />
      </div>
      <p className="break-all font-mono text-xs">
        {entry["command-line"] || "-"}
      </p>
      {info.length > 0 && (
        <p className="text-xs text-muted-foreground">{info.join(" · ")}</p>
      )}
      <Tabs value={tab} onValueChange={setTab}>
        <TabsList>
          <TabsTrigger value="packages">{t("tabs.packages")}</TabsTrigger>
          <TabsTrigger value="changelogs">{t("tabs.changelogs")}</TabsTrigger>
          {termLog && (
            <TabsTrigger value="termlog">{t("tabs.termlog")}</TabsTrigger>
          )}
        </TabsList>
        <TabsContent value="packages" className="mt-3">
          <PackagesTab host={host} entry={entry} />
        </TabsContent>
        <TabsContent value="changelogs" className="mt-3">
          <TransactionChangelogs host={host} entry={entry} />
        </TabsContent>
        {termLog && (
          <TabsContent value="termlog" className="mt-3">
            <TermLog host={host} entry={entry} />
          </TabsContent>
        )}
      </Tabs>
    </div>
  );
}

/** The packages a transaction changed, with Copy list and each one's Changelog. */
function PackagesTab({
  host,
  entry,
}: {
  host: HostRef;
  entry: AptHistoryEntry;
}) {
  const { t } = useTranslation("apt-history");
  const [copied, setCopied] = useState(false);
  const [changelog, setChangelog] = useState<AptHistoryPackage | null>(null);
  const packages = entry.packages ?? [];
  return (
    <div className="space-y-2">
      <Button
        variant="outline"
        size="sm"
        className="h-7"
        disabled={packages.length === 0}
        onClick={() => {
          void copyText(changesAsText(packages)).then(setCopied);
        }}
      >
        <Copy className="mr-1.5 h-3.5 w-3.5" />
        {copied ? t("copied") : t("copyList")}
      </Button>
      {packages.length === 0 ? (
        <p className="text-sm text-muted-foreground">{t("noPackages")}</p>
      ) : (
        <div className="max-h-72 overflow-auto">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t("packageColumns.action")}</TableHead>
                <TableHead>{t("packageColumns.package")}</TableHead>
                <TableHead>{t("packageColumns.arch")}</TableHead>
                <TableHead>{t("packageColumns.oldVersion")}</TableHead>
                <TableHead>{t("packageColumns.newVersion")}</TableHead>
                <TableHead>{t("packageColumns.automatic")}</TableHead>
                <TableHead className="w-8" />
              </TableRow>
            </TableHeader>
            <TableBody>
              {packages.map((p, i) => (
                <TableRow
                  key={`${p.package}-${p.arch ?? ""}-${String(i)}`}
                  onDoubleClick={
                    p["new-version"]
                      ? () => {
                          setChangelog(p);
                        }
                      : undefined
                  }
                >
                  <TableCell>
                    {t(`actions.${p.action}`, { defaultValue: p.action })}
                  </TableCell>
                  <TableCell className="break-all">{p.package}</TableCell>
                  <TableCell>{p.arch}</TableCell>
                  <TableCell className="break-all">
                    {p["old-version"]}
                  </TableCell>
                  <TableCell className="break-all">
                    {p["new-version"]}
                  </TableCell>
                  <TableCell>{p.automatic ? t("yes") : ""}</TableCell>
                  <TableCell>
                    {/* A removed package usually has no changelog installed any more. */}
                    <Button
                      variant="ghost"
                      size="sm"
                      className="h-7"
                      disabled={!p["new-version"]}
                      aria-label={t("changelogOf", { name: p.package })}
                      onClick={() => {
                        setChangelog(p);
                      }}
                    >
                      {t("changelog")}
                    </Button>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </div>
      )}
      <InstalledChangelogDialog
        host={host}
        change={changelog}
        onClose={() => {
          setChangelog(null);
        }}
      />
    </div>
  );
}
