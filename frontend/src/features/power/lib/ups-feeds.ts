import i18n from "@/lib/i18n";
import type { NutServer, UpsDevice, UpsFeed } from "../types/ups";

export type ProtectionTone = "ok" | "warn" | "muted";

export interface ProtectionView {
  label: string;
  tone: ProtectionTone;
  /** One line on what the verdict rests on. */
  hint: string;
}

/** How a node feed's verdict reads. Only "Not protected" is a warning. */
export function protectionView(f: UpsFeed): ProtectionView {
  switch (f.protection) {
    case "protected":
      return {
        label: i18n.t("power:upsFeeds.protected"),
        tone: "ok",
        hint: f.login_address === "" ? i18n.t("power:upsFeeds.itsUpsmonIsLoggedIn") : i18n.t("power:upsFeeds.upsmonLoggedInFrom", { address: f.login_address }),
      };
    case "not_protected":
      return {
        label: i18n.t("power:upsFeeds.notProtected"),
        tone: "warn",
        hint: i18n.t("power:upsFeeds.noUpsmonOnItIs"),
      };
    case "checked_elsewhere":
      return { label: i18n.t("power:upsFeeds.checkedElsewhere"), tone: "muted", hint: i18n.t("power:upsFeeds.markedAsShuttingDown") };
    case "node_offline":
      return { label: i18n.t("power:upsFeeds.nodeOffline"), tone: "muted", hint: i18n.t("power:upsFeeds.theNodeIsDown") };
    default:
      return {
        label: i18n.t("power:upsFeeds.notCheckedYet"),
        tone: "muted",
        hint: i18n.t("power:upsFeeds.nexaraHasNotListedThis"),
      };
  }
}

/** A feed's name: a node with its cluster, as the health pill names it, or the label. */
export function feedName(f: UpsFeed): string {
  if (f.kind === "label") return f.label;
  return f.cluster_name === "" ? f.node_name : `${f.node_name} (${f.cluster_name})`;
}

/**
 * The system a upsmon.conf MONITOR line names, ups@host[:port]. An IPv6 host
 * goes in brackets, as NUT's upscli_splitaddr reads a bare one's first colon
 * as the start of the port. A loopback host, which Nexara running on the NUT
 * box may use, would be the node itself, so it is left for the operator.
 */
export function upsmonSystem(upsName: string, server: NutServer | undefined): string {
  if (server === undefined) return `${upsName}@<nut server>`;
  const h = server.host;
  const loopback = /^127\.\d+\.\d+\.\d+$/.test(h) || h === "::1" || /(^|\.)localhost$/i.test(h);
  const host = loopback ? `<address of ${server.name}>` : h.includes(":") ? `[${h}]` : h;
  return server.port === 3493 ? `${upsName}@${host}` : `${upsName}@${host}:${String(server.port)}`;
}

/**
 * Across the UPSes: how many node feeds have a verdict, how many of them are
 * protected, and the names of those that are not. A node two UPSes power
 * counts once per UPS, since each must find its upsmon. A UPS whose server is
 * not polled is left out, as the health pill leaves it out.
 */
export function protectionSummary(devices: UpsDevice[]): { judged: number; protected: number; unprotected: string[] } {
  let judged = 0;
  let protectedCount = 0;
  const unprotected = new Set<string>();
  for (const d of devices) {
    if (!d.server_enabled) continue;
    for (const f of d.feeds) {
      if (f.protection === "protected") {
        judged++;
        protectedCount++;
      } else if (f.protection === "not_protected") {
        judged++;
        unprotected.add(feedName(f));
      }
    }
  }
  return { judged, protected: protectedCount, unprotected: [...unprotected] };
}
