import { describe, expect, it } from "vitest";
import {
  checkStorageRetention,
  newStorageRetention,
  storageRetentionCreate,
  storageRetentionEdit,
  storageRetentionOf,
} from "./storage-retention";

const opened = (prune?: string, max?: number) =>
  storageRetentionOf({
    storage: "store01",
    type: "dir",
    ...(prune !== undefined ? { "prune-backups": prune } : {}),
    ...(max !== undefined ? { "max-protected-backups": max } : {}),
  });

function changed(
  was: ReturnType<typeof opened>,
  edit: (v: ReturnType<typeof opened>) => void,
) {
  const now = structuredClone(was);
  edit(now);
  return storageRetentionEdit(was, now);
}

describe("storage retention", () => {
  it("a new storage keeps all backups", () => {
    expect(storageRetentionCreate(newStorageRetention())).toEqual({
      "prune-backups": "keep-all=1",
    });
  });

  it.each([
    ["no change", opened("keep-last=3"), () => undefined, {}, []],
    [
      "a count changed, written in Proxmox's order",
      opened("keep-last=3"),
      (v: ReturnType<typeof opened>) => {
        v.retention.keep["keep-weekly"] = "2";
      },
      { "prune-backups": "keep-last=3,keep-weekly=2" },
      [],
    ],
    [
      "all counts emptied",
      opened("keep-last=3,keep-weekly=2"),
      (v: ReturnType<typeof opened>) => {
        v.retention.keep["keep-last"] = "";
        v.retention.keep["keep-weekly"] = "";
      },
      {},
      ["prune-backups"],
    ],
    [
      "max protected set, then -1 for unlimited",
      opened(undefined, 5),
      (v: ReturnType<typeof opened>) => {
        v.maxProtected = "-1";
      },
      { "max-protected-backups": "-1" },
      [],
    ],
    [
      "max protected emptied",
      opened(undefined, 5),
      (v: ReturnType<typeof opened>) => {
        v.maxProtected = "";
      },
      {},
      ["max-protected-backups"],
    ],
  ])("Edit sends %s", (_name, was, edit, params, del) => {
    expect(changed(was, edit)).toEqual({ params, delete: del });
  });

  it("refuses a keep count under 1 and a maximum under -1", () => {
    const value = opened("keep-last=3");
    value.retention.keep["keep-daily"] = "0";
    value.maxProtected = "-2";
    expect(checkStorageRetention(value)).toMatchObject({
      keep: { "keep-daily": expect.any(String) as string },
      maxProtected: expect.any(String) as string,
    });
  });
});
