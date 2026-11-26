import { describe, expect, it } from "vitest";
import type { PBSGroupListItem } from "../api/pbs-namespace-queries";
import type { PBSSnapshot } from "../types/backup";
import { contentGroups } from "./pbs-content";

function snap(ns: string, id: string, time: number): PBSSnapshot {
  return {
    id: `${ns}-${id}-${String(time)}`,
    pbs_server_id: "pbs-1",
    datastore: "datastore01",
    backup_type: "vm",
    backup_id: id,
    backup_time: time,
    size: 1,
    verified: false,
    protected: false,
    comment: "",
    owner: "alice@pbs",
    last_seen_at: "",
    created_at: "",
    updated_at: "",
    ns,
    verify_state: "",
    crypt_mode: "",
  };
}

function listed(id: string, count: number, comment: string): PBSGroupListItem {
  return {
    "backup-type": "vm",
    "backup-id": id,
    "last-backup": count === 0 ? 0 : 9,
    "backup-count": count,
    owner: "alice@pbs",
    comment,
  };
}

// PBS's Content tree: a group is one guest's snapshots in one namespace of a
// datastore, newest first; PBS's own list of the namespace shown adds each
// group's comment and the groups Nexara has read no snapshot of.
describe("contentGroups", () => {
  it.each<[string, PBSSnapshot[], PBSGroupListItem[] | undefined, unknown[][]]>(
    [
      [
        "one id in two namespaces is two groups",
        [snap("", "100", 1), snap("ns01", "100", 2)],
        undefined,
        [
          ["", "100", 1, 1, ""],
          ["ns01", "100", 1, 2, ""],
        ],
      ],
      [
        "snapshots counted, the newest first",
        [snap("ns01", "100", 1), snap("ns01", "100", 3)],
        undefined,
        [["ns01", "100", 2, 3, ""]],
      ],
      [
        "PBS's list adds its comment and an empty group",
        [snap("ns01", "100", 1)],
        [listed("100", 1, "note01"), listed("101", 0, "")],
        [
          ["ns01", "100", 1, 1, "note01"],
          ["ns01", "101", 0, 0, ""],
        ],
      ],
    ],
  )("%s", (_, snapshots, groups, want) => {
    const live =
      groups === undefined
        ? undefined
        : { pbsId: "pbs-1", store: "datastore01", ns: "ns01", groups };
    const got = contentGroups(snapshots, live);
    expect(
      got.map((g) => [g.ns, g.backup_id, g.count, g.lastBackup, g.comment]),
    ).toEqual(want);
    expect(got[0]?.snapshots[0]?.backup_time).toBe(want[0]?.[3]);
  });
});
