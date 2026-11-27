// Datacenter → Cluster's Join Information and corosync links, as Proxmox
// builds them (pve-manager www/manager6/dc/Cluster.js, dc/ClusterEdit.js).

import { toBase64 } from "@/lib/base64-text";
import type {
  ClusterJoinInfo,
  CorosyncNode,
} from "../api/cluster-options-queries";

/** The corosync link numbers Proxmox has: 0 to 7. */
export const COROSYNC_LINKS = [0, 1, 2, 3, 4, 5, 6, 7] as const;

/** A node's address on link `n` (its ringN_addr), "" for none. */
export function linkAddress(node: CorosyncNode, n: number): string {
  const value = node[`ring${String(n)}_addr`];
  return typeof value === "string" ? value : "";
}

/** The links any of the nodes has, in order: the Link columns to show. */
export function linksInUse(nodes: readonly CorosyncNode[]): number[] {
  return COROSYNC_LINKS.filter((n) =>
    nodes.some((node) => linkAddress(node, n) !== ""),
  );
}

/** What Proxmox's Join Information encodes (Cluster.js onClusterInfo). */
export interface JoinInformation {
  ipAddress: string;
  fingerprint: string;
  peerLinks: Record<number, string>;
  ring_addr: string[];
  totem: unknown;
  pveVersion?: string;
}

/**
 * The join information of the node the answer came from (preferred_node), or
 * null when the answer names none Proxmox lists: there is then no cluster to
 * join. pveVersion only when Proxmox sends one (pve-cluster 9.1.17).
 */
export function joinInformation(data: ClusterJoinInfo): JoinInformation | null {
  const node = data.nodelist?.find((n) => n.name === data.preferred_node);
  if (node === undefined) return null;
  const peerLinks: Record<number, string> = {};
  const ringAddr: string[] = [];
  for (const n of COROSYNC_LINKS) {
    const address = linkAddress(node, n);
    if (address !== "") {
      peerLinks[n] = address;
      ringAddr.push(address);
    }
  }
  const info: JoinInformation = {
    ipAddress: node.pve_addr ?? "",
    fingerprint: node.pve_fp ?? "",
    peerLinks,
    ring_addr: ringAddr,
    totem: data.totem ?? {},
  };
  const version = data["pve-version"];
  if (version) info.pveVersion = version;
  return info;
}

/** The text to paste into the new node's Join Cluster dialog: base64 of the JSON (ClusterEdit.js). */
export function joinInformationText(info: JoinInformation): string {
  return toBase64(JSON.stringify(info));
}
