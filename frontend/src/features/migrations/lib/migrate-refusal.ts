import type { TFunction } from "i18next";
import type {
  MigrateNodeRefusal,
  MigratePreconditions,
} from "../types/migration";

/**
 * The nodes Proxmox's Migrate window refuses as the guest's target, each with
 * the reason in Proxmox's terms: mapped resources, an HA rule or a version that
 * would drop the guest's identity, and for a stopped VM a storage the node
 * lacks (a running VM moves its disks itself). A node with none of them is
 * allowed, as qemu-server lists every allowed node with an empty object.
 */
export function refusedTargets(
  pre: MigratePreconditions | undefined,
  isContainer: boolean,
  t: TFunction<"vms">,
): Map<string, string> {
  const refused = new Map<string, string>();
  const stoppedVM = !isContainer && pre?.running === false;
  for (const [node, why] of Object.entries(pre?.not_allowed_nodes ?? {})) {
    const reasons = refusalReasons(why, stoppedVM, t);
    // Proxmox's window offers a stopped VM only its allowed_nodes, so a node
    // outside them is refused even for a reason Nexara cannot decode.
    if (
      reasons.length === 0 &&
      stoppedVM &&
      pre.allowed_nodes &&
      !pre.allowed_nodes.includes(node)
    ) {
      reasons.push(t("migrateRefusedOther"));
    }
    if (reasons.length > 0) refused.set(node, reasons.join("; "));
  }
  return refused;
}

function refusalReasons(
  why: MigrateNodeRefusal,
  withStorages: boolean,
  t: TFunction<"vms">,
): string[] {
  const reasons: string[] = [];
  const identity = why.guest_identity_unsupported;
  if (identity) {
    reasons.push(
      t("migrateRefusedIdentity", {
        version: identity.version,
        required: identity.required_version,
      }),
    );
  }
  for (const ha of why.blocking_ha_resources ?? []) {
    const key =
      ha.cause === "resource-affinity"
        ? "migrateRefusedHAAffinity"
        : ha.cause === "node-affinity"
          ? "migrateRefusedHANode"
          : "migrateRefusedHA";
    reasons.push(t(key, { sid: ha.sid }));
  }
  if (why.unavailable_resources?.length) {
    reasons.push(
      t("migrateRefusedResources", {
        resources: why.unavailable_resources.join(", "),
      }),
    );
  }
  if (withStorages && why.unavailable_storages?.length) {
    reasons.push(
      t("migrateRefusedStorages", {
        storages: why.unavailable_storages.join(", "),
      }),
    );
  }
  return reasons;
}
