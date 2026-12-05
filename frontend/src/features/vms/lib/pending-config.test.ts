import { describe, expect, it } from "vitest";
import {
  containerRevertFields,
  pendingChanges,
  type PendingConfigRow,
} from "./pending-config";

// GET …/pending's rows as config_with_pending_array builds them. Proxmox's
// grid counts a key as changed when its pending value is not empty or its
// removal is queued (1, or 2 when forced).
describe("pendingChanges", () => {
  it.each<[string, PendingConfigRow, unknown]>([
    [
      "a changed key",
      { key: "cores", value: "2", pending: "4" },
      { key: "cores", current: "2", next: "4", removal: false },
    ],
    [
      "a key added at the next start",
      { key: "usb0", pending: "spice" },
      { key: "usb0", current: undefined, next: "spice", removal: false },
    ],
    [
      "a queued removal",
      { key: "net1", value: "virtio,bridge=vmbr0", delete: 1 },
      {
        key: "net1",
        current: "virtio,bridge=vmbr0",
        next: undefined,
        removal: true,
      },
    ],
    [
      "a forced removal of a key the VM has only queued",
      { key: "serial0", delete: 2 },
      { key: "serial0", current: undefined, next: undefined, removal: true },
    ],
    ["an unchanged key", { key: "memory", value: "2048" }, undefined],
    [
      "an empty pending value",
      { key: "memory", value: "2048", pending: "" },
      undefined,
    ],
  ])("%s", (_name, row, want) => {
    expect(pendingChanges([row]).get(row.key)).toEqual(want);
  });
});

describe("containerRevertFields", () => {
  it.each([
    [["tty"], "d1", { revert: "tty", digest: "d1" }],
    [["tty", "cmode"], "", { revert: "tty,cmode" }],
  ])("%j with digest %j", (keys, digest, want) => {
    expect(containerRevertFields(keys, digest)).toEqual(want);
  });
});
