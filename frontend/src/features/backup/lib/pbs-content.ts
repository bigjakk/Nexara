import i18n from "@/lib/i18n";
import type { PBSGroupListItem } from "../api/pbs-namespace-queries";
import type { StateTone } from "../components/StateText";
import type { PBSSnapshot } from "../types/backup";
import { pbsGroupKey } from "./pbs-namespace";
import { RETENTION_KEYS } from "./prune-summary";
import type { RetentionDraft } from "./retention";

/*
 * The Snapshots tab as PBS's Content view (www/datastore/Content.js): one
 * datastore and namespace at a time there, any of them or all here.
 */

/** What the tab shows; null is every datastore, or every namespace ("" the root). */
export interface ContentView {
  store: string | null;
  ns: string | null;
}

/** The tab's first view: every datastore and every namespace (operator decision 5). */
export const ALL_CONTENT: ContentView = { store: null, ns: null };

/** Whether a snapshot is in the view: its datastore, and exactly its namespace. */
export function inView(snap: PBSSnapshot, view: ContentView): boolean {
  return (
    (view.store === null || snap.datastore === view.store) &&
    (view.ns === null || snap.ns === view.ns)
  );
}

/**
 * The namespaces the Namespace filter offers below the root, sorted: those
 * the view's datastore (or every one) holds snapshots in, and those PBS lists
 * for it (`listed`), empty ones included.
 */
export function namespaceOptions(
  snapshots: readonly PBSSnapshot[],
  store: string | null,
  listed: readonly string[] = [],
): string[] {
  const found = snapshots
    .filter((s) => store === null || s.datastore === store)
    .map((s) => s.ns);
  return [...new Set([...found, ...listed])]
    .filter((ns) => ns !== "")
    .sort((a, b) => a.localeCompare(b));
}

/** A snapshot's last verification, as PBS's Verify State column words it. */
export function verifyLabel(state: string): { tone: StateTone; text: string } {
  if (state === "ok") {
    return { tone: "ok", text: i18n.t("backup:pbsContent.verified") };
  }
  if (state === "failed") {
    return { tone: "bad", text: i18n.t("backup:pbsContent.verifyFailed") };
  }
  return { tone: "idle", text: i18n.t("backup:pbsContent.notVerified") };
}

const CRYPT_TEXT: Record<string, string> = {
  none: "backup:pbsContent.cryptNone",
  mixed: "backup:pbsContent.cryptMixed",
  "sign-only": "backup:pbsContent.cryptSigned",
  encrypt: "backup:pbsContent.cryptEncrypted",
};

/** A crypt mode as PBS's Encrypted column words it (Utils.js cryptText); "-" until read. */
export function cryptLabel(mode: string): string {
  const key = CRYPT_TEXT[mode];
  return key === undefined ? "-" : i18n.t(key);
}

/** A backup group of the view: one guest's snapshots in one namespace of a datastore. */
export interface ContentGroup {
  /** pbsGroupKey's. */
  key: string;
  pbs_server_id: string;
  datastore: string;
  ns: string;
  backup_type: string;
  backup_id: string;
  /** Its snapshots Nexara has read, newest first. */
  snapshots: PBSSnapshot[];
  /** How many snapshots it holds. */
  count: number;
  /** Its newest snapshot's time, Unix seconds; 0 when it holds none. */
  lastBackup: number;
  owner: string;
  /** The first line of its note, which only PBS's own list carries; "" otherwise. */
  comment: string;
}

/** PBS's own list of the groups of the one datastore and namespace shown. */
export interface LiveGroups {
  pbsId: string;
  store: string;
  ns: string;
  groups: readonly PBSGroupListItem[];
}

/**
 * The view's backup groups, as PBS's Content view builds its tree (onLoad):
 * the snapshots by datastore, namespace, type and id, newest first. PBS's own
 * list of the one datastore and namespace shown adds each group's comment, and
 * the groups with no snapshot Nexara has read.
 */
export function contentGroups(
  snapshots: readonly PBSSnapshot[],
  live?: LiveGroups,
): ContentGroup[] {
  const groups = new Map<string, ContentGroup>();
  for (const snap of snapshots) {
    const key = pbsGroupKey(snap);
    const group = groups.get(key) ?? {
      key,
      pbs_server_id: snap.pbs_server_id,
      datastore: snap.datastore,
      ns: snap.ns,
      backup_type: snap.backup_type,
      backup_id: snap.backup_id,
      snapshots: [],
      count: 0,
      lastBackup: 0,
      owner: snap.owner,
      comment: "",
    };
    group.snapshots.push(snap);
    groups.set(key, group);
  }
  for (const group of groups.values()) {
    group.snapshots.sort((a, b) => b.backup_time - a.backup_time);
    group.count = group.snapshots.length;
    group.lastBackup = group.snapshots[0]?.backup_time ?? 0;
  }
  if (live !== undefined) addLiveGroups(groups, live);
  return [...groups.values()].sort(
    (a, b) =>
      a.datastore.localeCompare(b.datastore) ||
      a.ns.localeCompare(b.ns) ||
      a.backup_type.localeCompare(b.backup_type) ||
      a.backup_id.localeCompare(b.backup_id, undefined, { numeric: true }),
  );
}

/** PBS's own list into the groups: each one's comment, and those Nexara has read no snapshot of. */
function addLiveGroups(groups: Map<string, ContentGroup>, live: LiveGroups) {
  for (const item of live.groups) {
    const ref = {
      pbs_server_id: live.pbsId,
      datastore: live.store,
      ns: live.ns,
      backup_type: item["backup-type"],
      backup_id: item["backup-id"],
    };
    const key = pbsGroupKey(ref);
    const known = groups.get(key);
    if (known !== undefined) {
      known.comment = item.comment ?? "";
      continue;
    }
    groups.set(key, {
      ...ref,
      key,
      snapshots: [],
      count: item["backup-count"],
      lastBackup: item["last-backup"],
      owner: item.owner ?? "",
      comment: item.comment ?? "",
    });
  }
}

/** No keep count set: PBS's prune default, which keeps everything (PrunePanel.js). */
export const NO_KEEPS: RetentionDraft = {
  keepAll: false,
  keep: Object.fromEntries(
    RETENTION_KEYS.map(([key]) => [key, ""]),
  ) as RetentionDraft["keep"],
};
