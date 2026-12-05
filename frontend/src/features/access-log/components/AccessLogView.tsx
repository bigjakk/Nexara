import {
  type ReactNode,
  useCallback,
  useEffect,
  useId,
  useMemo,
  useRef,
  useState,
} from "react";
import { useTranslation } from "react-i18next";
import {
  ChartColumn,
  Filter,
  Loader2,
  MoreHorizontal,
  TriangleAlert,
} from "lucide-react";

import { Panel } from "@/components/page/Panel";
import { QueryStateNotice } from "@/components/QueryStateNotice";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { formatBytes, formatExactDateTime } from "@/lib/format";
import type { HostRef } from "@/lib/host-ref";
import { cn } from "@/lib/utils";
import {
  ACCESS_LOG_PAGE,
  LIVE_LIMIT,
  LIVE_MS,
  useAccessLog,
  useAccessLogReader,
} from "../api/access-log-queries";
import {
  NO_ACCESS_LOG_FILTERS,
  STATUS_PRESETS,
  accessLogParams,
  activeFilterCount,
  type AccessLogFilters,
} from "../lib/access-log-filters";
import { AccessLogStatsDialog } from "./AccessLogStatsDialog";
import type {
  AccessLogEntry,
  AccessLogGap,
  AccessLogPage,
} from "../types/access-log";

/** What the pages read so far could not show: gaps, dated copies, invalid lines. */
interface Problems {
  gaps: AccessLogGap[];
  dated: string[];
  invalid: number;
}

const NO_PROBLEMS: Problems = { gaps: [], dated: [], invalid: 0 };

function addProblems(into: Problems, page: AccessLogPage): Problems {
  return {
    gaps: [...into.gaps, ...(page.gaps ?? [])],
    dated: [...new Set([...into.dated, ...(page["dated-copies"] ?? [])])],
    invalid: into.invalid + page["invalid-lines"],
  };
}

function statusClass(status: number | undefined): string {
  if (status === undefined) return "text-muted-foreground";
  if (status >= 500) return "text-destructive";
  if (status >= 400) return "text-amber-600 dark:text-amber-400";
  return "";
}

/**
 * A host's API access log as Proxmox's Access Log panel shows it
 * (proxmox-widget-toolkit panel/AccessLogView.js, pve-manager 9.2.31): the newest
 * requests first, paged back as the view scrolls; Live mode follows the log
 * every few seconds; filters on user, client, method, status, path and time.
 * Serves a Proxmox VE node and a PBS server.
 */
export function AccessLogView({
  host,
  notice,
}: {
  host: HostRef;
  /** Replaces the failure notice for a read PBS refused, when it has something to say. */
  notice?: ((error: unknown) => ReactNode) | undefined;
}) {
  const { t } = useTranslation("access-log");
  const ids = useId();
  const [live, setLive] = useState(true);
  const [applied, setApplied] = useState<AccessLogFilters>(
    NO_ACCESS_LOG_FILTERS,
  );
  const [draft, setDraft] = useState<AccessLogFilters>(NO_ACCESS_LOG_FILTERS);
  const [open, setOpen] = useState(false);
  const [statsOpen, setStatsOpen] = useState(false);
  const [restart, setRestart] = useState(0);
  const params = useMemo(() => accessLogParams(applied, live), [applied, live]);
  const query = useAccessLog(host, params, restart);
  const count = activeFilterCount(applied, live);
  const startOver = useCallback(() => {
    setRestart((n) => n + 1);
  }, []);

  const apply = (next: AccessLogFilters) => {
    setDraft(next);
    setApplied(next);
  };
  const set = <K extends keyof AccessLogFilters>(
    key: K,
    value: AccessLogFilters[K],
  ) => {
    setDraft((d) => ({ ...d, [key]: value }));
  };
  const field = (
    key: Exclude<keyof AccessLogFilters, "authIdExact">,
    label: string,
    props: { type?: string; list?: string; width?: string } = {},
  ) => (
    <div className="space-y-1">
      <Label htmlFor={`${ids}-${key}`} className="text-xs">
        {label}
      </Label>
      <Input
        id={`${ids}-${key}`}
        type={props.type ?? "text"}
        list={props.list}
        className={cn("h-8", props.width ?? "w-40")}
        value={draft[key]}
        onChange={(e) => {
          set(key, e.target.value);
        }}
        onKeyDown={(e) => {
          if (e.key === "Enter") apply(draft);
        }}
      />
    </div>
  );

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
        <>
          <Button
            variant={live ? "default" : "outline"}
            size="sm"
            aria-pressed={live}
            onClick={() => {
              setLive((v) => !v);
            }}
          >
            {t("live")}
          </Button>
          <Button
            variant="outline"
            size="sm"
            aria-expanded={open}
            onClick={() => {
              setOpen((v) => !v);
            }}
          >
            <Filter className="mr-1.5 h-3.5 w-3.5" />
            {count > 0 ? t("filtersCount", { count }) : t("filters")}
          </Button>
          <Button
            variant="outline"
            size="sm"
            onClick={() => {
              setStatsOpen(true);
            }}
          >
            <ChartColumn className="mr-1.5 h-3.5 w-3.5" />
            {t("statistics")}
          </Button>
        </>
      }
    >
      {open && (
        <div className="flex flex-wrap items-end gap-3 px-[18px] pb-3">
          {field("authId", t("fields.user"))}
          <label className="flex h-8 items-center gap-2 text-sm">
            <input
              type="checkbox"
              className="rounded border"
              checked={draft.authIdExact}
              onChange={(e) => {
                set("authIdExact", e.target.checked);
              }}
            />
            {t("fields.userExact")}
          </label>
          {field("client", t("fields.client"))}
          {field("method", t("fields.method"), { width: "w-24" })}
          {field("status", t("fields.status"), {
            list: `${ids}-statuses`,
            width: "w-32",
          })}
          <datalist id={`${ids}-statuses`}>
            {(
              Object.keys(STATUS_PRESETS) as (keyof typeof STATUS_PRESETS)[]
            ).map((preset) => (
              <option key={preset} value={preset}>
                {t(`presets.${preset}`)}
              </option>
            ))}
          </datalist>
          {field("path", t("fields.path"), { width: "w-52" })}
          {field("pathGroup", t("fields.pathGroup"))}
          {field("search", t("fields.search"))}
          {!live &&
            field("since", t("fields.since"), {
              type: "datetime-local",
              width: "w-52",
            })}
          {!live &&
            field("until", t("fields.until"), {
              type: "datetime-local",
              width: "w-52",
            })}
          <Button
            size="sm"
            onClick={() => {
              apply(draft);
            }}
          >
            {t("apply")}
          </Button>
          <Button
            variant="ghost"
            size="sm"
            disabled={count === 0 && draft === applied}
            onClick={() => {
              apply(NO_ACCESS_LOG_FILTERS);
            }}
          >
            {t("clear")}
          </Button>
        </div>
      )}
      <AccessLogStatsDialog
        host={host}
        open={statsOpen}
        filters={params}
        onOpenChange={setStatsOpen}
        onFilter={(patch) => {
          apply({ ...applied, ...patch });
        }}
      />
      {query.data ? (
        <AccessLogRows
          // A new read starts over: its own cursors, nothing followed yet.
          key={`${params.toString()}|${String(restart)}`}
          host={host}
          params={params}
          pages={query.data.pages}
          live={live}
          hasOlder={query.hasNextPage}
          loadingOlder={query.isFetchingNextPage}
          olderFailed={query.isFetchNextPageError}
          loadOlder={() => void query.fetchNextPage()}
          restart={startOver}
          onFilter={(patch) => {
            apply({ ...applied, ...patch });
          }}
        />
      ) : (
        <div className="px-[18px] pb-1">
          {notice?.(query.error) ?? (
            <QueryStateNotice
              query={query}
              subject={t("subject")}
              empty={t("empty")}
              skeletonClassName="h-64 w-full"
            />
          )}
        </div>
      )}
    </Panel>
  );
}

function AccessLogRows({
  host,
  params,
  pages,
  live,
  hasOlder,
  loadingOlder,
  olderFailed,
  loadOlder,
  restart,
  onFilter,
}: {
  host: HostRef;
  params: URLSearchParams;
  pages: AccessLogPage[];
  live: boolean;
  hasOlder: boolean;
  loadingOlder: boolean;
  olderFailed: boolean;
  loadOlder: () => void;
  restart: () => void;
  onFilter: (patch: Partial<AccessLogFilters>) => void;
}) {
  const { t } = useTranslation("access-log");
  const read = useAccessLogReader(host);
  const first = pages[0];
  // Newer requests live mode followed with, newest first, over the pages.
  const [newer, setNewer] = useState<AccessLogEntry[]>([]);
  const [extra, setExtra] = useState<Problems>(NO_PROBLEMS);
  const head = useRef(first?.["head-cursor"]);
  const followed = useRef(0);
  const scroller = useRef<HTMLDivElement>(null);
  const [detail, setDetail] = useState<AccessLogEntry | null>(null);

  useEffect(() => {
    if (!live) return;
    let stopped = false;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const tick = async () => {
      const atTop = (scroller.current?.scrollTop ?? 0) <= 5;
      if (atTop && !document.hidden) {
        if (head.current === undefined) {
          // The log has no complete line yet: read it from the start again.
          restart();
          return;
        }
        try {
          const q = new URLSearchParams(params);
          q.set("limit", String(ACCESS_LOG_PAGE));
          q.set("after", head.current);
          const page = await read(q);
          if (stopped) return;
          const entries = page.entries ?? [];
          followed.current += entries.length;
          // A rotation or a gap, or too many to keep: start over.
          if (!page.complete || followed.current > LIVE_LIMIT) {
            restart();
            return;
          }
          if (entries.length > 0) setNewer((n) => [...entries, ...n]);
          head.current = page["head-cursor"] ?? head.current;
          setExtra((p) => addProblems(p, page));
        } catch (error) {
          if (stopped) return;
          // A busy node (503) is asked again; anything else starts over.
          const status = (error as { status?: number }).status;
          if (status !== 503) {
            restart();
            return;
          }
        }
      }
      if (!stopped) timer = setTimeout(() => void tick(), LIVE_MS);
    };
    timer = setTimeout(() => void tick(), LIVE_MS);
    return () => {
      stopped = true;
      clearTimeout(timer);
    };
  }, [live, params, read, restart]);

  const problems = pages.reduce(addProblems, extra);
  const entries = [...newer, ...pages.flatMap((p) => p.entries ?? [])];
  const searchedBackTo = pages.reduce<number | undefined>(
    (min, p) => p["searched-back-to"] ?? min,
    undefined,
  );
  const hasAgent = entries.some((e) => e["user-agent"] !== undefined);

  const problemTexts = [
    problems.gaps.length > 0
      ? t("problems.gaps", {
          files: [...new Set(problems.gaps.map((g) => g.file))].join(", "),
        })
      : "",
    problems.dated.length > 0
      ? t("problems.dated", { files: problems.dated.join(", ") })
      : "",
    problems.invalid > 0
      ? t("problems.invalid", { count: problems.invalid })
      : "",
  ].filter((s) => s !== "");

  return (
    <>
      {problemTexts.length > 0 && (
        <p className="flex items-center gap-1.5 px-[18px] pb-2 text-xs text-amber-600 dark:text-amber-400">
          <TriangleAlert className="h-3.5 w-3.5 shrink-0" />
          {problemTexts.join(" ")}
        </p>
      )}
      <div
        ref={scroller}
        className="max-h-[600px] overflow-auto border-y"
        onScroll={(e) => {
          const el = e.currentTarget;
          // Page back while the end is within two screens, as Proxmox's view does.
          if (
            hasOlder &&
            !loadingOlder &&
            !olderFailed &&
            el.scrollHeight - el.scrollTop - el.clientHeight <
              2 * el.clientHeight
          ) {
            loadOlder();
          }
        }}
      >
        {entries.length === 0 ? (
          <p className="px-[18px] py-3 text-sm text-muted-foreground">
            {t("empty")}
          </p>
        ) : (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t("fields.time")}</TableHead>
                <TableHead>{t("fields.user")}</TableHead>
                <TableHead>{t("fields.client")}</TableHead>
                <TableHead>{t("fields.method")}</TableHead>
                <TableHead>{t("fields.path")}</TableHead>
                <TableHead>{t("fields.status")}</TableHead>
                {hasAgent && <TableHead>{t("fields.userAgent")}</TableHead>}
                <TableHead className="w-8" />
              </TableRow>
            </TableHeader>
            <TableBody>
              {entries.map((e, i) => (
                <TableRow
                  // Requests can share a second, and nothing else names one.
                  key={`${String(e.time)}-${String(i)}`}
                  onDoubleClick={() => {
                    setDetail(e);
                  }}
                >
                  <TableCell className="whitespace-nowrap">
                    {formatExactDateTime(e.time * 1000)}
                  </TableCell>
                  <TableCell>{e["auth-id"]}</TableCell>
                  <TableCell>{e.client}</TableCell>
                  <TableCell>{e.method}</TableCell>
                  <TableCell className="max-w-[28rem] break-all font-mono text-xs">
                    {e.uri}
                  </TableCell>
                  <TableCell className={statusClass(e.status)}>
                    {e.status ?? t("fields.unknown")}
                  </TableCell>
                  {hasAgent && (
                    <TableCell className="max-w-[16rem] truncate">
                      {e["user-agent"]}
                    </TableCell>
                  )}
                  <TableCell>
                    <RowMenu
                      entry={e}
                      onFilter={onFilter}
                      onDetails={() => {
                        setDetail(e);
                      }}
                    />
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        )}
      </div>
      <div className="flex flex-wrap items-center gap-3 px-[18px] py-2 text-xs text-muted-foreground">
        {hasOlder && (
          <Button
            variant="ghost"
            size="sm"
            className="h-7"
            disabled={loadingOlder}
            onClick={loadOlder}
          >
            {t("older")}
          </Button>
        )}
        {olderFailed && (
          <span className="text-destructive">{t("olderFailed")}</span>
        )}
        {searchedBackTo !== undefined && (
          <span>
            {t("searchedBackTo", {
              time: formatExactDateTime(searchedBackTo * 1000),
            })}
          </span>
        )}
      </div>
      <DetailsDialog
        entry={detail}
        onClose={() => {
          setDetail(null);
        }}
      />
    </>
  );
}

/** A row's Filter by Client, User and Path, and its Details (AccessLogView.js onItemContextMenu). */
function RowMenu({
  entry,
  onFilter,
  onDetails,
}: {
  entry: AccessLogEntry;
  onFilter: (patch: Partial<AccessLogFilters>) => void;
  onDetails: () => void;
}) {
  const { t } = useTranslation("access-log");
  // The path filter does not look at the query.
  const path = entry.uri?.split("?")[0];
  const short = (v: string) => (v.length > 60 ? `${v.slice(0, 59)}…` : v);
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button
          variant="ghost"
          size="icon"
          className="h-7 w-7"
          aria-label={t("menu.actions")}
        >
          <MoreHorizontal className="h-4 w-4" />
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end">
        {entry.client && (
          <DropdownMenuItem
            onSelect={() => {
              onFilter({ client: entry.client ?? "" });
            }}
          >
            {t("menu.byClient", { value: short(entry.client) })}
          </DropdownMenuItem>
        )}
        {entry["auth-id"] && (
          <DropdownMenuItem
            onSelect={() => {
              onFilter({ authId: entry["auth-id"] ?? "" });
            }}
          >
            {t("menu.byUser", { value: short(entry["auth-id"]) })}
          </DropdownMenuItem>
        )}
        {path && (
          <DropdownMenuItem
            onSelect={() => {
              onFilter({ path });
            }}
          >
            {t("menu.byPath", { value: short(path) })}
          </DropdownMenuItem>
        )}
        <DropdownMenuItem onSelect={onDetails}>
          {t("menu.details")}
        </DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

/** One request's fields, those the log line settled (AccessLogView.js showDetails). */
function DetailsDialog({
  entry,
  onClose,
}: {
  entry: AccessLogEntry | null;
  onClose: () => void;
}) {
  const { t } = useTranslation("access-log");
  const rows: [string, string | undefined][] = entry
    ? [
        [t("fields.time"), formatExactDateTime(entry.time * 1000)],
        [t("fields.user"), entry["auth-id"]],
        [t("fields.client"), entry.client],
        [t("fields.method"), entry.method],
        [t("fields.path"), entry.uri],
        [t("fields.httpVersion"), entry["http-version"]],
        [t("fields.requestLine"), entry["request-line"]],
        [t("fields.status"), String(entry.status ?? t("fields.unknown"))],
        [
          t("fields.size"),
          entry.size === undefined ? undefined : formatBytes(entry.size),
        ],
        [t("fields.userAgent"), entry["user-agent"]],
      ]
    : [];
  return (
    <Dialog
      open={entry !== null}
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DialogContent className="sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle>{t("details")}</DialogTitle>
        </DialogHeader>
        <dl className="grid max-h-[60vh] grid-cols-[8rem_1fr] gap-x-3 gap-y-1.5 overflow-auto text-sm">
          {rows
            .filter(([, value]) => value !== undefined && value !== "")
            .map(([label, value]) => (
              <div key={label} className="contents">
                <dt className="text-muted-foreground">{label}</dt>
                <dd className="break-all">{value}</dd>
              </div>
            ))}
        </dl>
      </DialogContent>
    </Dialog>
  );
}
