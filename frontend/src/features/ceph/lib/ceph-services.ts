import { cephVersion, compareCephVersions } from "./ceph-version";
import type { CephMetadata, CephMetaDaemon, CephStatus } from "../types/ceph";

/** How a daemon's version falls behind: Proxmox's Services panel (Services.js). */
export type VersionLag = "restart" | "upgrade";

export interface ServiceDaemon {
  name: string;
  version?: string | undefined;
  /** Behind the newest node version: restart picks up what its host has. */
  lag?: VersionLag | undefined;
  /** Monitor: in quorum. Manager: active. Metadata server: holds a rank. */
  detail:
    | "stopped"
    | "quorum"
    | "outOfQuorum"
    | "active"
    | "standby"
    | "rank"
    | "unknown";
  /** The metadata server's rank and Ceph's state, e.g. "up:active". */
  rank?: { rank: number; status: string } | undefined;
}

export interface ServiceOSDVersions {
  count: number;
  /** Each version the node's OSDs run, with its count and lag. */
  versions: {
    version?: string | undefined;
    count: number;
    lag?: VersionLag | undefined;
  }[];
}

export interface ServiceNode {
  node: string;
  /** The Ceph version installed on the node. */
  installed?: string | undefined;
  mon: ServiceDaemon[];
  mgr: ServiceDaemon[];
  mds: ServiceDaemon[];
  osds: ServiceOSDVersions;
}

export interface ServiceRows {
  newest?: string | undefined;
  nodes: ServiceNode[];
}

/** A node's installed version as a dotted string (parts, else Ceph's own). */
function installedVersion(
  node: CephMetadata["nodes"][number] | undefined,
): string | undefined {
  if (node === undefined) return undefined;
  if (node.parts.length > 0) return node.parts.join(".");
  return node.version === "" ? undefined : node.version;
}

/**
 * Proxmox's lag rule: a daemon behind the newest installed version is "restart"
 * when its host already has that version installed, else "upgrade".
 */
function lagOf(
  version: string | undefined,
  hostVersion: string | undefined,
  newest: string | undefined,
): VersionLag | undefined {
  if (version === undefined || newest === undefined) return undefined;
  if (compareCephVersions(version, newest) >= 0) return undefined;
  return hostVersion !== undefined &&
    compareCephVersions(hostVersion, newest) === 0
    ? "restart"
    : "upgrade";
}

/**
 * The Services panel's rows: per node its monitors, managers, metadata servers
 * and OSDs, each daemon with its role (the status's quorum, manager and
 * file-system maps) and its version marked against the newest installed.
 */
export function buildServiceRows(
  metadata: CephMetadata,
  status: CephStatus,
): ServiceRows {
  const installed = new Map(
    metadata.nodes.map((n) => [n.name, installedVersion(n)]),
  );
  const newest = [...installed.values()].reduce<string | undefined>(
    (max, v) =>
      v === undefined || (max !== undefined && compareCephVersions(v, max) <= 0)
        ? max
        : v,
    undefined,
  );
  const quorum = new Set(status.quorum_names);
  const standbys = new Set(status.mgrmap?.standbys ?? []);
  const ranks = new Map(status.fsmap?.by_rank.map((r) => [r.name, r]));

  const daemon = (
    d: CephMetaDaemon,
    detail: ServiceDaemon["detail"],
    rank?: ServiceDaemon["rank"],
  ): ServiceDaemon => {
    const version = cephVersion(d);
    return {
      name: d.name,
      version,
      lag: lagOf(version, installed.get(d.host), newest),
      // Proxmox: a service that is set up but reports no version is stopped.
      detail: d.service && version === undefined ? "stopped" : detail,
      rank,
    };
  };

  const byNode = new Map<string, ServiceNode>();
  const nodeRow = (name: string): ServiceNode => {
    let row = byNode.get(name);
    if (row === undefined) {
      row = {
        node: name,
        installed: installed.get(name),
        mon: [],
        mgr: [],
        mds: [],
        osds: { count: 0, versions: [] },
      };
      byNode.set(name, row);
    }
    return row;
  };
  for (const name of installed.keys()) nodeRow(name);

  for (const d of metadata.mon)
    nodeRow(d.host).mon.push(
      daemon(d, quorum.has(d.name) ? "quorum" : "outOfQuorum"),
    );
  for (const d of metadata.mgr) {
    const active = status.mgrmap?.active_name === d.name;
    nodeRow(d.host).mgr.push(
      daemon(
        d,
        active
          ? "active"
          : standbys.has(d.name) || d.addr
            ? "standby"
            : "unknown",
      ),
    );
  }
  for (const d of metadata.mds) {
    const held = ranks.get(d.name);
    nodeRow(d.host).mds.push(
      daemon(
        d,
        held !== undefined ? "rank" : d.addr ? "standby" : "unknown",
        held,
      ),
    );
  }
  for (const o of metadata.osd) {
    if (o.host === undefined || o.host === "") continue;
    const row = nodeRow(o.host);
    row.osds.count++;
    const version = cephVersion(o);
    const seen = row.osds.versions.find((v) => v.version === version);
    if (seen) seen.count++;
    else
      row.osds.versions.push({
        version,
        count: 1,
        lag: lagOf(version, row.installed, newest),
      });
  }

  return {
    newest,
    nodes: [...byNode.values()].sort((a, b) => a.node.localeCompare(b.node)),
  };
}
