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
  units?: string[];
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

/** The most lines the view keeps; past it the oldest go. */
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
 * leaves out the unit and identifier, and the first read also asks for the
 * identifiers and units present, for the filters' choices.
 */
export function journalQuery(
  read: JournalRead,
  filters: JournalFilters,
  withChoices: boolean,
): URLSearchParams {
  const q = new URLSearchParams({ structured: "1" });
  if (read.kind === "newest" || read.kind === "before") {
    q.set("lastentries", String(JOURNAL_PAGE));
  }
  if (read.kind === "before") q.set("endcursor", read.cursor);
  if (read.kind === "after") q.set("startcursor", read.cursor);
  if (read.kind === "span") {
    q.set("since", String(read.since));
    q.set("until", String(read.until));
  }
  if (filters.priority !== "") q.set("priority", filters.priority);
  if (filters.kernel) {
    q.set("kernel", "1");
  } else {
    if (filters.identifier !== "") q.set("service", filters.identifier);
    if (filters.unit !== "") q.set("unit", filters.unit);
  }
  if (withChoices) {
    q.set("identifiers", "1");
    q.set("units", "1");
  }
  return q;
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
