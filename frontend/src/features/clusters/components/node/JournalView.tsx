import {
  type KeyboardEvent,
  type ReactNode,
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
} from "react";
import { useTranslation } from "react-i18next";
import { Loader2 } from "lucide-react";
import { localDayStart } from "@/lib/local-day";

import { Panel } from "@/components/page/Panel";
import { QueryStateNotice } from "@/components/QueryStateNotice";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Segmented } from "@/components/ui/segmented";
import { formatDateValue, pad2 } from "@/lib/format";
import type { HostRef } from "@/lib/host-ref";
import { cn } from "@/lib/utils";
import {
  useNodeJournal,
  useNodeJournalReader,
} from "../../api/cluster-queries";
import {
  JOURNAL_MAX_LINES,
  JOURNAL_PRIORITIES,
  NO_JOURNAL_FILTERS,
  journalLineText,
  journalPriorityClass,
  journalQuery,
  keepNewest,
  spanEntries,
  type JournalFilters,
  type JournalRecords,
} from "../../lib/journal";

type Mode = "live" | "span";

/** How often live mode asks for newer lines while it is scrolled to the end. */
const FOLLOW_MS = 2000;

const SELECT_CLASS =
  "h-8 rounded-md border border-input bg-background px-2 text-sm";

/** A local calendar day as an <input type="date"> holds it. */
function dayValue(daysAgo: number): string {
  const d = new Date();
  d.setDate(d.getDate() - daysAgo);
  return `${String(d.getFullYear())}-${pad2(d.getMonth() + 1)}-${pad2(d.getDate())}`;
}

/** localDayStart for the span's days, which are never empty: Update is disabled while one is. */
function dayStart(value: string, days = 0): number {
  return localDayStart(value, days) ?? 0;
}

const LINE_TIME: Intl.DateTimeFormatOptions = {
  month: "short",
  day: "2-digit",
  hour: "2-digit",
  minute: "2-digit",
  second: "2-digit",
  hourCycle: "h23",
};

function lineTime(timeUS: number): string {
  return formatDateValue(timeUS / 1000, { exact: true, locale: LINE_TIME });
}

/**
 * The node's system log as Proxmox's journal view shows it (pve-manager
 * 9.2.4, widget-toolkit panel/JournalView.js): live, following the newest
 * lines and paging back, or a span of days; filtered on the node by minimum
 * priority, unit, identifier or kernel only, each line coloured by priority.
 */
export function JournalView({
  host,
  unit = "",
  notice,
}: {
  host: HostRef;
  /** Replaces the failure notice for a read PBS refused, when it has something to say. */
  notice?: ((error: unknown) => ReactNode) | undefined;
  /**
   * A service's log: the Unit filter starts at this unit and Reset returns to
   * it, as Proxmox's Service System Log presets its view (JournalView.js `unit`).
   */
  unit?: string | undefined;
}) {
  const { t } = useTranslation("clusters");
  const ids = useId();
  // What Reset returns to: no filter, or the service's unit.
  const preset: JournalFilters = { ...NO_JOURNAL_FILTERS, unit };
  const [mode, setMode] = useState<Mode>("live");
  const [filters, setFilters] = useState<JournalFilters>(preset);
  const [unitDraft, setUnitDraft] = useState(unit);
  const [identifierDraft, setIdentifierDraft] = useState("");
  const [sinceDay, setSinceDay] = useState(() => dayValue(3));
  const [untilDay, setUntilDay] = useState(() => dayValue(0));
  const [span, setSpan] = useState(() => ({
    since: dayStart(dayValue(3)),
    until: dayStart(dayValue(0), 1),
  }));
  // The identifiers and units present, asked for once, as Proxmox's view does.
  const [choices, setChoices] = useState<{
    identifiers: string[];
    units: string[];
  } | null>(null);
  // Counts Update presses: an unchanged span is read again, as in Proxmox.
  const [readNo, setReadNo] = useState(0);
  const read = useNodeJournalReader(host);
  const shown = mode === "live" ? null : span;
  const readKey = [mode, filters, shown, readNo] as const;
  const base = useNodeJournal(host, readKey, () =>
    journalQuery(
      shown ? { kind: "span", ...shown } : { kind: "newest" },
      filters,
      choices === null,
    ),
  );
  useEffect(() => {
    const d = base.data;
    if (choices === null && (d?.identifiers || d?.units)) {
      setChoices({ identifiers: d.identifiers ?? [], units: d.units ?? [] });
    }
  }, [base.data, choices]);

  const applyText = () => {
    setFilters((f) => ({
      ...f,
      unit: unitDraft.trim(),
      identifier: identifierDraft.trim(),
    }));
  };
  const textKeys = (e: KeyboardEvent<HTMLInputElement>) => {
    if (e.key === "Enter") applyText();
  };
  const filtered =
    JSON.stringify(filters) !== JSON.stringify(preset) ||
    unitDraft !== unit ||
    identifierDraft !== "";

  return (
    <Panel
      flush
      title={t("journalView.title")}
      aside={
        base.isFetching ? (
          <span className="flex items-center gap-1.5">
            <Loader2 className="h-3.5 w-3.5 animate-spin" />
            {t("journalView.loading")}
          </span>
        ) : undefined
      }
      actions={
        <>
          <Segmented
            aria-label={t("journalView.mode")}
            value={mode}
            onValueChange={setMode}
            options={[
              { value: "live", label: t("journalView.live") },
              { value: "span", label: t("journalView.span") },
            ]}
          />
          {mode === "span" && (
            <>
              <Input
                type="date"
                aria-label={t("journalView.since")}
                className="h-8 w-40"
                value={sinceDay}
                max={untilDay}
                onChange={(e) => {
                  setSinceDay(e.target.value);
                }}
              />
              <Input
                type="date"
                aria-label={t("journalView.until")}
                className="h-8 w-40"
                value={untilDay}
                min={sinceDay}
                onChange={(e) => {
                  setUntilDay(e.target.value);
                }}
              />
              <Button
                variant="outline"
                size="sm"
                disabled={sinceDay === "" || untilDay === ""}
                onClick={() => {
                  setSpan({
                    since: dayStart(sinceDay),
                    until: dayStart(untilDay, 1),
                  });
                  setReadNo((n) => n + 1);
                }}
              >
                {t("journalView.update")}
              </Button>
            </>
          )}
        </>
      }
    >
      <div className="flex flex-wrap items-end gap-3 px-[18px] pb-3">
        <div className="space-y-1">
          <Label htmlFor={`${ids}-priority`} className="text-xs">
            {t("journalView.priority")}
          </Label>
          <select
            id={`${ids}-priority`}
            className={SELECT_CLASS}
            value={filters.priority}
            onChange={(e) => {
              setFilters((f) => ({ ...f, priority: e.target.value }));
            }}
          >
            {JOURNAL_PRIORITIES.map((p) => (
              <option key={p} value={p}>
                {t(`journalView.priorities.${p === "" ? "all" : p}`)}
              </option>
            ))}
          </select>
        </div>
        <div className="space-y-1">
          <Label htmlFor={`${ids}-unit`} className="text-xs">
            {t("journalView.unit")}
          </Label>
          <Input
            id={`${ids}-unit`}
            list={`${ids}-units`}
            className="h-8 w-48"
            placeholder={t("journalView.all")}
            disabled={filters.kernel}
            value={unitDraft}
            onChange={(e) => {
              setUnitDraft(e.target.value);
            }}
            onKeyDown={textKeys}
            onBlur={applyText}
          />
          <datalist id={`${ids}-units`}>
            {choices?.units.map((u) => (
              <option key={u} value={u} />
            ))}
          </datalist>
        </div>
        <div className="space-y-1">
          <Label htmlFor={`${ids}-identifier`} className="text-xs">
            {t("journalView.identifier")}
          </Label>
          <Input
            id={`${ids}-identifier`}
            list={`${ids}-identifiers`}
            className="h-8 w-52"
            placeholder={t("journalView.identifierHint")}
            disabled={filters.kernel}
            value={identifierDraft}
            onChange={(e) => {
              setIdentifierDraft(e.target.value);
            }}
            onKeyDown={textKeys}
            onBlur={applyText}
          />
          <datalist id={`${ids}-identifiers`}>
            {choices?.identifiers.map((id) => (
              <option key={id} value={id} />
            ))}
          </datalist>
        </div>
        <label className="flex h-8 items-center gap-2 text-sm">
          <input
            type="checkbox"
            className="rounded border"
            checked={filters.kernel}
            onChange={(e) => {
              setFilters((f) => ({ ...f, kernel: e.target.checked }));
            }}
          />
          {t("journalView.kernel")}
        </label>
        <Button
          variant="ghost"
          size="sm"
          disabled={!filtered}
          onClick={() => {
            setFilters(preset);
            setUnitDraft(unit);
            setIdentifierDraft("");
          }}
        >
          {t("journalView.reset")}
        </Button>
      </div>
      {base.data ? (
        <JournalLines
          // A new read starts over: its own cursors, nothing paged or followed.
          key={JSON.stringify(readKey)}
          records={base.data}
          live={mode === "live"}
          since={shown?.since}
          filters={filters}
          read={read}
        />
      ) : (
        <div className="px-[18px] pb-1">
          {notice?.(base.error) ?? (
            <QueryStateNotice
              query={base}
              subject={t("journalView.subject")}
              empty={t("journalView.empty")}
              skeletonClassName="h-64 w-full"
            />
          )}
        </div>
      )}
    </Panel>
  );
}

/**
 * The lines of one read, and in live mode the pages before it and the lines
 * after it: older ones through its first cursor, newer ones through its last,
 * asked for every FOLLOW_MS while the view is scrolled to the end and the tab
 * is shown. Until a read carries a cursor, the newest page is read again, as
 * Proxmox's view does. At most JOURNAL_MAX_LINES are kept.
 */
function JournalLines({
  records,
  live,
  since,
  filters,
  read,
}: {
  records: JournalRecords;
  live: boolean;
  /** A span's start, in seconds; its read is its newest JOURNAL_MAX_LINES. */
  since?: number | undefined;
  filters: JournalFilters;
  read: (query: URLSearchParams) => Promise<JournalRecords>;
}) {
  const { t } = useTranslation("clusters");
  // Live mode keeps the newest JOURNAL_MAX_LINES as it pages and follows; a
  // span keeps the lines of its own days, shown from the top.
  const [start] = useState(() => {
    const page = { lines: records.entries, key0: 0, trimmed: false };
    if (since === undefined) return { buffer: keepNewest(page), more: false };
    const span = spanEntries(records.entries, since);
    return { buffer: { ...page, lines: span.entries }, more: span.more };
  });
  const [buffer, setBuffer] = useState(start.buffer);
  const [first, setFirst] = useState(records.first_cursor);
  const [olderState, setOlderState] = useState<
    "idle" | "loading" | "failed" | "none"
  >("idle");
  const last = useRef(records.last_cursor);
  const scroller = useRef<HTMLDivElement>(null);
  const atEnd = useRef(true);

  useEffect(() => {
    if (!live) return;
    let stopped = false;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const tick = async () => {
      if (atEnd.current && !document.hidden) {
        try {
          const following = last.current !== "";
          const next = await read(
            journalQuery(
              following
                ? { kind: "after", cursor: last.current }
                : { kind: "newest" },
              filters,
              false,
            ),
          );
          if (stopped) return;
          // An empty answer may carry no cursor: the position stays.
          if (next.last_cursor !== "") last.current = next.last_cursor;
          if (following) {
            if (next.entries.length > 0) {
              setBuffer((b) =>
                keepNewest({ ...b, lines: [...b.lines, ...next.entries] }),
              );
            }
          } else {
            setBuffer((b) =>
              keepNewest({
                lines: next.entries,
                key0: b.key0 + b.lines.length,
                trimmed: false,
              }),
            );
            setFirst(next.first_cursor);
          }
        } catch {
          // Asked again on the next tick.
        }
      }
      if (!stopped) {
        timer = setTimeout(() => void tick(), FOLLOW_MS);
      }
    };
    timer = setTimeout(() => void tick(), FOLLOW_MS);
    return () => {
      stopped = true;
      clearTimeout(timer);
    };
  }, [live, filters, read]);

  // Live mode keeps to the end while it is there; a span reads from the top.
  useLayoutEffect(() => {
    const el = scroller.current;
    if (el && live && atEnd.current) el.scrollTop = el.scrollHeight;
  }, [live, buffer]);

  const loadOlder = async () => {
    setOlderState("loading");
    try {
      const page = await read(
        journalQuery({ kind: "before", cursor: first }, filters, false),
      );
      if (page.entries.length === 0) {
        setOlderState("none");
        return;
      }
      setBuffer((b) =>
        keepNewest({
          lines: [...page.entries, ...b.lines],
          key0: b.key0 - page.entries.length,
          trimmed: b.trimmed,
        }),
      );
      if (page.first_cursor !== "") setFirst(page.first_cursor);
      setOlderState("idle");
    } catch {
      setOlderState("failed");
    }
  };

  const { lines, key0, trimmed } = buffer;
  return (
    <div
      ref={scroller}
      className="max-h-[600px] overflow-auto border-y bg-foreground/[0.03] px-[18px] py-3"
      onScroll={(e) => {
        const el = e.currentTarget;
        atEnd.current = el.scrollHeight - el.scrollTop - el.clientHeight <= 5;
      }}
    >
      {trimmed && (
        <p className="mb-2 text-xs text-muted-foreground">
          {t("journalView.trimmed", { max: String(JOURNAL_MAX_LINES) })}
        </p>
      )}
      {start.more && (
        <p className="mb-2 text-xs text-muted-foreground">
          {t("journalView.spanMore", { max: String(JOURNAL_MAX_LINES) })}
        </p>
      )}
      {live && first !== "" && !trimmed && olderState !== "none" && (
        <Button
          variant="ghost"
          size="sm"
          className="mb-2 h-7"
          disabled={olderState === "loading"}
          onClick={() => void loadOlder()}
        >
          {t("journalView.older")}
        </Button>
      )}
      {olderState === "failed" && (
        <p className="mb-2 text-xs text-destructive">
          {t("journalView.olderFailed")}
        </p>
      )}
      {lines.length === 0 ? (
        <p className="text-sm text-muted-foreground">
          {t("journalView.empty")}
        </p>
      ) : (
        <pre className="font-mono text-xs leading-relaxed">
          {lines.map((entry, i) =>
            entry.reboot ? (
              <span
                key={key0 + i}
                className="my-1.5 block border-t border-current pt-1 italic text-muted-foreground"
              >
                {entry.time_us ? `${lineTime(entry.time_us)} ` : ""}-- Reboot --
              </span>
            ) : (
              <span
                key={key0 + i}
                className={cn("block", journalPriorityClass(entry.priority))}
              >
                {journalLineText(entry, lineTime(entry.time_us), records.host)}
              </span>
            ),
          )}
        </pre>
      )}
    </div>
  );
}
