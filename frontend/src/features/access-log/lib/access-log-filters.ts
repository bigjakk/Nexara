/**
 * The access log's filters (proxmox-widget-toolkit panel/AccessLogView.js
 * getFilter): the text and exact filters go as typed, and the Status field
 * is one of four presets or a status code, sent as min and max status.
 */
export interface AccessLogFilters {
  authId: string;
  authIdExact: boolean;
  client: string;
  method: string;
  /** A preset (STATUS_PRESETS) or a status code; empty for any. */
  status: string;
  path: string;
  pathGroup: string;
  search: string;
  /** A local date and time, as an <input type="datetime-local"> holds it; used when not live. */
  since: string;
  until: string;
}

export const NO_ACCESS_LOG_FILTERS: AccessLogFilters = {
  authId: "",
  authIdExact: false,
  client: "",
  method: "",
  status: "",
  path: "",
  pathGroup: "",
  search: "",
  since: "",
  until: "",
};

/** Proxmox's presets, by the minimum and maximum status they stand for. */
export const STATUS_PRESETS = {
  success: { max_status: 399 },
  error: { min_status: 400 },
  "client-error": { min_status: 400, max_status: 499 },
  "server-error": { min_status: 500 },
} as const;

export type StatusPreset = keyof typeof STATUS_PRESETS;

/** The min_status and max_status a Status field stands for; a code is its own range. */
export function statusRange(status: string): {
  min_status?: number;
  max_status?: number;
} {
  const preset = (STATUS_PRESETS as Record<string, object>)[status];
  if (preset) return preset;
  const code = Number(status);
  return Number.isInteger(code) && code >= 100 && code <= 999
    ? { min_status: code, max_status: code }
    : {};
}

/** A datetime-local value as unix seconds, or null when it is empty or unreadable. */
function unixOf(local: string): number | null {
  if (local === "") return null;
  const ms = new Date(local).getTime();
  return Number.isNaN(ms) ? null : Math.floor(ms / 1000);
}

/** How many fields a filter sets, for the Filters button. */
export function activeFilterCount(f: AccessLogFilters, live: boolean): number {
  const text = [
    f.authId,
    f.client,
    f.method,
    f.status,
    f.path,
    f.pathGroup,
    f.search,
  ];
  const times = live ? [] : [f.since, f.until];
  return [...text, ...times].filter((v) => v.trim() !== "").length;
}

/**
 * The filters as the route's query. Since and Until apply only when the view
 * is not live, and Until counts to the end of its minute, as Proxmox's does.
 */
export function accessLogParams(
  f: AccessLogFilters,
  live: boolean,
): URLSearchParams {
  const q = new URLSearchParams();
  const text: [string, string][] = [
    ["auth_id", f.authId],
    ["client", f.client],
    ["method", f.method],
    ["path", f.path],
    ["path_group", f.pathGroup],
    ["search", f.search],
  ];
  for (const [key, value] of text) {
    // An exact value can end in a space (the statistics list them so).
    const v = key === "auth_id" && f.authIdExact ? value : value.trim();
    if (v !== "") q.set(key, v);
  }
  if (f.authIdExact && f.authId !== "") q.set("auth_id_exact", "true");
  for (const [key, value] of Object.entries(statusRange(f.status.trim()))) {
    q.set(key, String(value));
  }
  if (!live) {
    const since = unixOf(f.since);
    const until = unixOf(f.until);
    if (since !== null) q.set("since", String(since));
    if (until !== null) q.set("until", String(until + 59));
  }
  return q;
}
