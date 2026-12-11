import { describe, expect, it } from "vitest";
import i18n from "@/lib/i18n";
import type { MigrateNodeRefusal } from "../types/migration";
import { refusedTargets } from "./migrate-refusal";

const t = i18n.getFixedT("en", "vms");

// What Proxmox's Migrate window refuses: a missing storage bars a stopped VM
// only, as a running VM moves its disks; the other reasons refuse every guest,
// and a node listed with no reason ({}) is allowed.
describe("refusedTargets", () => {
  const identity: MigrateNodeRefusal = {
    guest_identity_unsupported: {
      version: "9.2.32",
      required_version: "9.2.33",
    },
  };
  const storage: MigrateNodeRefusal = { unavailable_storages: ["store01"] };
  const cases: [
    string,
    MigrateNodeRefusal,
    boolean,
    boolean,
    string | undefined,
  ][] = [
    [
      "identity, running VM",
      identity,
      true,
      false,
      "runs Proxmox VE 9.2.32; this guest needs 9.2.33 or later",
    ],
    [
      "identity, container",
      identity,
      true,
      true,
      "runs Proxmox VE 9.2.32; this guest needs 9.2.33 or later",
    ],
    [
      "HA rule",
      {
        blocking_ha_resources: [{ sid: "vm:102", cause: "resource-affinity" }],
      },
      true,
      false,
      "HA resource vm:102 has negative affinity to this guest there",
    ],
    [
      "mapped resource",
      { unavailable_resources: ["hostpci0"] },
      true,
      false,
      "mapped resources hostpci0 are not available there",
    ],
    [
      "storage, stopped VM",
      storage,
      false,
      false,
      "storage store01 is not available there; started, the VM could move its disks",
    ],
    ["storage, running VM", storage, true, false, undefined],
    ["allowed node ({}), stopped VM", {}, false, false, undefined],
  ];
  it.each(cases)("%s", (_name, why, running, isContainer, want) => {
    const refused = refusedTargets(
      {
        running,
        local_disks: [],
        moves_local_disks: false,
        not_allowed_nodes: { "pve-02": why },
      },
      isContainer,
      t,
    );
    expect(refused.get("pve-02")).toBe(want);
  });
});

// A stopped VM is offered only its allowed_nodes: a node refused for a key
// Nexara cannot decode ({} here) is refused, a running one is not judged by them.
describe("refusedTargets, allowed_nodes", () => {
  it.each([
    [false, "Proxmox does not allow it there"],
    [true, undefined],
  ])("running %s", (running, want) => {
    const refused = refusedTargets(
      {
        running,
        local_disks: [],
        moves_local_disks: false,
        not_allowed_nodes: { "pve-02": {} },
        allowed_nodes: ["pve-03"],
      },
      false,
      t,
    );
    expect(refused.get("pve-02")).toBe(want);
  });
});
