/**
 * The structured system log, after widget-toolkit's panel/JournalView.js: the
 * reads it makes and how a line reads. A structured read is GET
 * …/nodes/:node/journal?structured=1 (pve-manager 9.2.4).
 */

/** One journal line, or a reboot marker (reboot, with its time only). */
export interface JournalEntry {
  reboot?: boolean;
  /** Microseconds since the epoch. */
  time_us: number;
  identifier?: string;
  pid?: number;
  message?: string;
  /** 0 (emerg) to 7 (debug); absent reads as 6, as in Proxmox's view. */
  priority?: number;
}

export interface JournalRecords {
  /** For endcursor: the entries before this read. */
  first_cursor: string;
  /** For startcursor: the entries after it. */
  last_cursor: string;
  host?: string;
  identifiers?: string[];
  entries: JournalEntry[];
}

/** The filters, applied server side: Proxmox's Filter toolbar. */
export interface JournalFilters {
  /** "" is All; otherwise that level and every more severe one. */
  priority: string;
  unit: string;
  identifier: string;
  kernel: boolean;
}

export const NO_JOURNAL_FILTERS: JournalFilters = {
  priority: "",
  unit: "",
  identifier: "",
  kernel: false,
};

/**
 * The services whose log is under another unit than the id Proxmox's service
 * list gives them: as a filter, a bare postfix matches nothing on the Debian 13
 * these filters need, and syslog is only an alias of rsyslog.
 */
const SERVICE_UNITS = new Map([
  ["postfix", "postfix.service"],
  ["syslog", "rsyslog.service"],
]);

/** The unit to filter the journal by for a service of the host's service list. */
export function serviceUnit(service: string): string {
  return SERVICE_UNITS.get(service) ?? service;
}

/**
 * Proxmox's Minimum Priority choices, "" being All: Emergency (0) to
 * Informational (6); Debug is not one of them.
 */
export const JOURNAL_PRIORITIES = [
  "",
  "0",
  "1",
  "2",
  "3",
  "4",
  "5",
  "6",
] as const;

/** How many lines a live read starts with, and pages back by. */
export const JOURNAL_PAGE = 500;

/**
 * The most lines the view keeps; past it the oldest go. Also a span read's
 * lastentries, which the route caps at the same 5000 (MaxJournalEntries).
 */
export const JOURNAL_MAX_LINES = 5000;

/**
 * The view's lines, oldest first: key0 is the React key of the first, so a
 * line keeps its key as pages come and go. trimmed says some went, which ends
 * paging back: the cursor before them went with them.
 */
export interface JournalBuffer {
  lines: JournalEntry[];
  key0: number;
  trimmed: boolean;
}

/** The buffer kept to JOURNAL_MAX_LINES, its oldest lines dropped. */
export function keepNewest(buffer: JournalBuffer): JournalBuffer {
  const over = buffer.lines.length - JOURNAL_MAX_LINES;
  return over > 0
    ? {
        lines: buffer.lines.slice(over),
        key0: buffer.key0 + over,
        trimmed: true,
      }
    : buffer;
}

/** One read: the newest page, the page before a cursor, what came after one, or a span. */
export type JournalRead =
  | { kind: "newest" }
  | { kind: "before"; cursor: string }
  | { kind: "after"; cursor: string }
  | { kind: "span"; since: number; until: number };

/**
 * The query of one read, as JournalView's doLoad builds it: kernel-only
 * leaves out the unit and identifier. Unlike Proxmox's, no read of the lines
 * asks for the filters' choices (useJournalChoices). A span is read as its
 * newest JOURNAL_MAX_LINES (spanEntries): a whole span can pass what one
 * answer may carry, and Proxmox caps a read only back from an end (its reader
 * refuses lastentries beside since).
 */
export function journalQuery(
  read: JournalRead,
  filters: JournalFilters,
): URLSearchParams {
  const q = new URLSearchParams({ structured: "1" });
  if (read.kind === "newest" || read.kind === "before") {
    q.set("lastentries", String(JOURNAL_PAGE));
  }
  if (read.kind === "before") q.set("endcursor", read.cursor);
  if (read.kind === "after") q.set("startcursor", read.cursor);
  if (read.kind === "span") {
    q.set("until", String(read.until));
    q.set("lastentries", String(JOURNAL_MAX_LINES));
  }
  if (filters.priority !== "") q.set("priority", filters.priority);
  if (filters.kernel) {
    q.set("kernel", "1");
  } else {
    if (filters.identifier !== "") q.set("service", filters.identifier);
    if (filters.unit !== "") q.set("unit", filters.unit);
  }
  return q;
}

/**
 * A span's lines from the read of its newest JOURNAL_MAX_LINES, which can
 * reach back before since (seconds): those are dropped. more says the span
 * may hold earlier lines than these: the read came back full and none of it
 * was before the span.
 */
export function spanEntries(
  entries: JournalEntry[],
  since: number,
): { entries: JournalEntry[]; more: boolean } {
  const start = entries.findIndex((e) => e.time_us >= since * 1_000_000);
  if (start === -1) return { entries: [], more: false };
  const lines = entries.filter((e) => !e.reboot).length;
  return {
    entries: entries.slice(start),
    more: start === 0 && lines >= JOURNAL_MAX_LINES,
  };
}

/**
 * The line after its timestamp, as journalctl writes it: host, identifier,
 * [pid], message. A message's continuation lines are indented under where it
 * starts, as Proxmox's view does.
 */
export function journalLineText(
  entry: JournalEntry,
  time: string,
  host: string | undefined,
): string {
  const pid = entry.pid !== undefined ? `[${String(entry.pid)}]` : "";
  const prefix = `${time} ${host ? `${host} ` : ""}${entry.identifier ?? ""}${pid}: `;
  const message = (entry.message ?? "").replace(
    /\n/g,
    `\n${" ".repeat(prefix.length)}`,
  );
  return prefix + message;
}

/** A priority's colour, after Proxmox's pmx-journal-prio-N classes. */
export function journalPriorityClass(priority: number | undefined): string {
  const p = priority ?? 6;
  if (p <= 2) return "font-semibold text-destructive";
  if (p === 3) return "text-destructive";
  if (p === 4) return "text-amber-700 dark:text-amber-400";
  if (p === 5) return "font-semibold";
  if (p === 7) return "text-muted-foreground";
  return "";
}
