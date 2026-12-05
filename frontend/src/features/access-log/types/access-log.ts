/**
 * Proxmox's API access log (pve-manager 9.3, and PBS's own): the page the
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
