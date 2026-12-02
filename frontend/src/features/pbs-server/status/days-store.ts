import { useSyncExternalStore } from "react";

/** PBS's "Days to show": 1 to 60, 30 by default (Dashboard.js). */
export const SUMMARY_DAYS_MIN = 1;
export const SUMMARY_DAYS_MAX = 60;
const DEFAULT_DAYS = 30;
const KEY = "nexara.pbs-server.dashboard-days";

/** A whole number of days within PBS's range, or null for anything else. */
export function validDays(value: unknown): number | null {
  const n = typeof value === "string" ? Number(value) : value;
  return typeof n === "number" &&
    Number.isInteger(n) &&
    n >= SUMMARY_DAYS_MIN &&
    n <= SUMMARY_DAYS_MAX
    ? n
    : null;
}

function load(): number {
  try {
    return validDays(window.localStorage.getItem(KEY)) ?? DEFAULT_DAYS;
  } catch {
    return DEFAULT_DAYS;
  }
}

// The days the Dashboard's Task Summary and Longest Tasks cover, kept in this
// browser. A module-level value read through useSyncExternalStore, so the field
// in the Dashboard's header and the two cards agree. It is a setting of the
// browser, not of the session, and is no zustand store (src/stores holds those).
let days = load();
const listeners = new Set<() => void>();

export function setSummaryDays(next: number): void {
  const valid = validDays(next);
  if (valid === null || valid === days) return;
  days = valid;
  try {
    window.localStorage.setItem(KEY, String(valid));
  } catch {
    // A preference, not state worth failing for.
  }
  listeners.forEach((listener) => {
    listener();
  });
}

function subscribe(listener: () => void): () => void {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}

/** The days to show, as the Dashboard's "Days to show" sets them. */
export function useSummaryDays(): number {
  return useSyncExternalStore(
    subscribe,
    () => days,
    () => days,
  );
}
