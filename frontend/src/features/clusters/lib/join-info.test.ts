import { describe, expect, it } from "vitest";
import { fromBase64 } from "@/lib/base64-text";
import { joinInformation, joinInformationText } from "./join-info";

describe("joinInformation", () => {
  // /cluster/config/join's shape (pve-cluster ClusterConfig.pm join_info).
  const totem = {
    cluster_name: "cluster01",
    interface: { 0: { linknumber: 0 }, 1: { linknumber: 1 } },
  };
  const nodelist = [
    {
      name: "pve-01",
      nodeid: 1,
      quorum_votes: 1,
      ring0_addr: "192.0.2.11",
      ring1_addr: "192.0.2.21",
      pve_addr: "192.0.2.11",
      pve_fp: "AA:BB:CC:01",
    },
    {
      name: "pve-02",
      nodeid: 2,
      quorum_votes: 1,
      ring0_addr: "192.0.2.12",
      ring1_addr: "192.0.2.22",
      pve_addr: "192.0.2.12",
      pve_fp: "AA:BB:CC:02",
    },
  ];
  const pve02 = {
    ipAddress: "192.0.2.12",
    fingerprint: "AA:BB:CC:02",
    peerLinks: { 0: "192.0.2.12", 1: "192.0.2.22" },
    ring_addr: ["192.0.2.12", "192.0.2.22"],
    totem,
  };
  // Proxmox's Join Cluster dialog decodes it as base64 of this JSON (ClusterEdit.js).
  it.each([
    [
      "the preferred node's",
      { preferred_node: "pve-02", nodelist, totem },
      pve02,
    ],
    [
      "with the version Proxmox sends",
      { preferred_node: "pve-02", nodelist, totem, "pve-version": "9.3.1" },
      { ...pve02, pveVersion: "9.3.1" },
    ],
  ])("%s", (_name, data, want) => {
    const info = joinInformation(data);
    if (info === null) throw new Error("no join information");
    const decoded: unknown = JSON.parse(
      fromBase64(joinInformationText(info)) ?? "",
    );
    expect(decoded).toEqual(want);
  });
});
