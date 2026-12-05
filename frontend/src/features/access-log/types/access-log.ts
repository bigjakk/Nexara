/**
 * Proxmox's API access log (pve-manager 9.2.31, and PBS's own): the page the
 * route answers, under Proxmox's hyphenated names.
 */
export interface AccessLogEntry {
  "auth-id"?: string;
  client?: string;
  "http-version"?: string;
  method?: string;
  /** Only returned to root@pam: it carries the query values. */
  "request-line"?: string;
  size?: number;
  status?: number;
  /** When the request was logged, unix seconds. */
  time: number;
  uri?: string;
  /** The node's offset to UTC, seconds. */
  "utc-offset": number;
  /** PBS's; a Proxmox VE node's log has none. */
  "user-agent"?: string;
}

/** A part of the log a page skipped, as it could not be read. */
export interface AccessLogGap {
  end?: number;
  file: string;
  reason: "too-large" | "damaged";
  start: number;
}

export interface AccessLogPage {
  /** This page and the ones before it covered the log without a gap; with `after`, it holds every request since. */
  complete: boolean;
  "dated-copies"?: string[];
  entries: AccessLogEntry[] | null;
  gaps: AccessLogGap[] | null;
  "head-cursor"?: string;
  "invalid-lines": number;
  "next-cursor"?: string;
  "searched-back-to"?: number;
}

/** The requests of a table row, a histogram bucket or the total; errors only for a known status. */
export interface AccessLogCounts {
  "client-errors": number;
  requests: number;
  "server-errors": number;
  unauthenticated: number;
}

/** A value with the most requests; `key` is missing for the requests that have none. */
export interface AccessLogStatRow extends AccessLogCounts {
  key?: string;
  /** When the newest of its requests got logged, unix seconds. */
  last: number;
}

export interface AccessLogStatTable {
  others: AccessLogCounts;
  rows: AccessLogStatRow[] | null;
  tracked: number;
  /** There were more values than get counted separately. */
  truncated: boolean;
}

/** GET …/access-log/stats. */
export interface AccessLogStats {
  "auth-ids": AccessLogStatTable;
  clients: AccessLogStatTable;
  "path-groups": AccessLogStatTable;
  statuses: AccessLogStatTable;
  /** PBS's; a Proxmox VE node has no such table. */
  "user-agents"?: AccessLogStatTable;
  complete: boolean;
  gaps: AccessLogGap[] | null;
  histogram: {
    bucket: number;
    counts: AccessLogCounts[] | null;
    /** The start of the first bucket, unix seconds. */
    start: number;
  };
  "invalid-lines": number;
  since: number;
  /** Why the counting stopped before the oldest file ended. */
  stopped?: "read-budget" | "parse-budget" | "damaged";
  total: AccessLogCounts;
  until: number;
}
