import i18n from "@/lib/i18n";
import type { StateTone } from "../components/StateText";
import type { PBSSnapshot } from "../types/backup";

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
