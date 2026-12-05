import type { AptHistoryEntry, AptHistoryPackage } from "../types/apt-history";

/**
 * The apt history's rules, as proxmox-widget-toolkit's node/APTUtils.js and
 * node/APTHistory.js state them.
 */

export type AptStatus = "ok" | "failed" | "interrupted" | "running";

/** What a transaction ended as: an error is Failed, no end time is Running or Interrupted. */
export function aptStatus(entry: AptHistoryEntry): AptStatus {
  if (entry.error) return "failed";
  if (entry["end-time"] === undefined) {
    return entry.running === true ? "running" : "interrupted";
  }
  return "ok";
}

/**
 * The seconds a transaction took: null while it has no end time, and a
 * negative number when the clock was set back (the log has one second and
 * local time).
 */
export function aptDuration(entry: AptHistoryEntry): number | null {
  const end = entry["end-time"];
  return end === undefined ? null : end - entry["start-time"];
}

/** "<1s", "45s", "2m 5s", "1h 3m 2s": Proxmox's human duration. */
export function durationText(seconds: number): string {
  if (seconds < 1) return "<1s";
  const parts: [number, string][] = [
    [Math.floor(seconds / 86400), "d"],
    [Math.floor((seconds % 86400) / 3600), "h"],
    [Math.floor((seconds % 3600) / 60), "m"],
    [Math.floor(seconds % 60), "s"],
  ];
  return parts
    .filter(([n]) => n > 0)
    .map(([n, unit]) => `${String(n)}${unit}`)
    .join(" ");
}

/** The actions in the order apt logs them. */
export const APT_ACTIONS = [
  "install",
  "reinstall",
  "upgrade",
  "downgrade",
  "remove",
  "purge",
  "disappear",
] as const;

/** Packages whose major version names a release: base-files is Debian's, ceph-base Ceph's. */
const RELEASE_PACKAGES = new Map([
  ["base-files", "Debian"],
  ["ceph-base", "Ceph"],
]);

function major(version: string | undefined): number {
  return parseInt((version ?? "").replace(/^\d+:/, ""), 10);
}

/** "Debian 12 → 13" for a release package whose major version changed; the epoch is not a version. */
export function releaseChanges(packages: AptHistoryPackage[] | null): string[] {
  return (packages ?? []).flatMap((change) => {
    const name = RELEASE_PACKAGES.get(change.package);
    const from = major(change["old-version"]);
    const to = major(change["new-version"]);
    return name && Number.isInteger(from) && Number.isInteger(to) && from !== to
      ? [`${name} ${String(from)} → ${String(to)}`]
      : [];
  });
}

/** How many packages each action changed, for the Changes column, in apt's order. */
export function actionCounts(
  packages: AptHistoryPackage[] | null,
): [action: string, count: number][] {
  const counts = new Map<string, number>();
  for (const { action } of packages ?? []) {
    counts.set(action, (counts.get(action) ?? 0) + 1);
  }
  return APT_ACTIONS.flatMap((a) => {
    const n = counts.get(a);
    return n ? [[a, n] as [string, number]] : [];
  });
}

/** "old → new", or the one version a change has. */
export function versionsText(change: AptHistoryPackage): string {
  const oldVersion = change["old-version"];
  const newVersion = change["new-version"];
  return oldVersion && newVersion && oldVersion !== newVersion
    ? `${oldVersion} → ${newVersion}`
    : (newVersion ?? oldVersion ?? "");
}

/** The package list as plain text for the clipboard ("->", one change per line). */
export function changesAsText(changes: AptHistoryPackage[]): string {
  const counts = new Map<string, number>();
  for (const c of changes)
    counts.set(c.package, (counts.get(c.package) ?? 0) + 1);
  return changes
    .map((c) => {
      // Multiarch packages can change for several architectures at once.
      const name =
        (counts.get(c.package) ?? 0) > 1 && c.arch
          ? `${c.package}:${c.arch}`
          : c.package;
      const oldVersion = c["old-version"];
      const newVersion = c["new-version"];
      const versions =
        oldVersion && newVersion && oldVersion !== newVersion
          ? `${oldVersion} -> ${newVersion}`
          : newVersion || oldVersion;
      const line = versions ? `${name}: ${versions}` : name;
      return c.action === "upgrade" ? `${line}\n` : `${line} (${c.action})\n`;
    })
    .join("");
}

/** A transaction's name: its start time with its index, as the apt log tells two in one second apart. */
export function transactionId(entry: AptHistoryEntry): string {
  return `${String(entry["start-time"])}.${String(entry["start-index"])}`;
}

export interface AptHistoryFilters {
  status: "all" | AptStatus;
  /** Only transactions that changed the major release of Debian or Ceph. */
  major: boolean;
  /** A day as an <input type="date"> holds it; the day counts whole. */
  since: string;
  until: string;
  /** Package name parts, separated by spaces or commas. */
  packages: string;
  /** Text of the command line, the requester, the comment or the error. */
  search: string;
}

export const NO_APT_FILTERS: AptHistoryFilters = {
  status: "all",
  major: false,
  since: "",
  until: "",
  packages: "",
  search: "",
};

export function packageTerms(text: string): string[] {
  return text
    .toLowerCase()
    .split(/[\s,]+/)
    .filter((t) => t !== "");
}

/** The changes whose package name holds one of the terms. */
export function matchingChanges(
  packages: AptHistoryPackage[] | null,
  terms: string[],
): AptHistoryPackage[] {
  return (packages ?? []).filter((c) =>
    terms.some((t) => c.package.includes(t)),
  );
}

/** A day's local midnight in unix seconds, `days` later; null for an empty field. */
function dayStart(value: string, days = 0): number | null {
  if (value === "") return null;
  const [y = 0, m = 1, d = 1] = value.split("-").map(Number);
  return Math.floor(new Date(y, m - 1, d + days).getTime() / 1000);
}

export function filtersActive(f: AptHistoryFilters): boolean {
  return (
    f.status !== "all" ||
    f.major ||
    f.since !== "" ||
    f.until !== "" ||
    packageTerms(f.packages).length > 0 ||
    f.search.trim() !== ""
  );
}

/** The transactions that pass the filters (APTHistory.js applyFilters), newest first. */
export function filterHistory(
  entries: AptHistoryEntry[],
  f: AptHistoryFilters,
): AptHistoryEntry[] {
  const terms = packageTerms(f.packages);
  const search = f.search.trim().toLowerCase();
  const since = dayStart(f.since) ?? -Infinity;
  const until = dayStart(f.until, 1) ?? Infinity;
  return entries
    .filter(
      (e) =>
        (f.status === "all" || aptStatus(e) === f.status) &&
        (!f.major || releaseChanges(e.packages).length > 0) &&
        e["start-time"] >= since &&
        e["start-time"] < until &&
        (terms.length === 0 || matchingChanges(e.packages, terms).length > 0) &&
        (search === "" ||
          [e["command-line"], e["requested-by"], e.comment, e.error].some((v) =>
            v?.toLowerCase().includes(search),
          )),
    )
    .sort(
      (a, b) =>
        b["start-time"] - a["start-time"] ||
        b["start-index"] - a["start-index"],
    );
}

/**
 * The versions a package's Changelog opens at, from a transaction's change
 * (APTHistory.js showChangelog): an upgrade reads from the old version, a
 * downgrade from the new one (the entries it reverted), anything else from the
 * start; it reads up to the new version, and for a downgrade up to the old.
 */
export function changelogRange(change: AptHistoryPackage): {
  since: string;
  to: string;
} {
  const oldVersion = change["old-version"];
  const newVersion = change["new-version"];
  const changed = oldVersion !== newVersion;
  const since = changed
    ? (
        { upgrade: oldVersion, downgrade: newVersion } as Record<
          string,
          string | undefined
        >
      )[change.action]
    : undefined;
  return {
    since: since ?? "",
    to: (change.action === "downgrade" ? oldVersion : newVersion) ?? "",
  };
}
